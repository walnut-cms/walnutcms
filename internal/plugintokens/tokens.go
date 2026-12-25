// Package plugintokens mints and validates sidecar run tokens. A token is
// bound to one run: it carries the permissions a super admin approved and
// stops working the moment the run ends, the plugin is disabled, or its
// approval is revoked.
package plugintokens

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type Info struct {
	ID       string
	PluginID string
	SiteID   string
	RunID    string
	// JobID is set for job runs: the one job this run may work on.
	JobID     string
	Scopes    []string
	CreatedBy string
}

func (i *Info) HasScope(scope string) bool {
	if i == nil {
		return false
	}
	for _, s := range i.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

var ErrInvalid = errors.New("invalid plugin token")

// lastUsedResolution bounds how often a token's last_used_at is written, so
// a busy importer does not turn every API call into an extra write.
const lastUsedResolution = time.Minute

type tokenRow struct {
	ID            string
	PluginID      string
	SiteID        string
	RunID         *string
	Scopes        models.JSONStringSlice
	ExpiresAt     *time.Time
	RevokedAt     *time.Time
	LastUsedAt    *time.Time
	CreatedBy     *string
	RunStatus     *string
	RunLease      *time.Time
	RunJobID      *string
	Enabled       bool
	ApprovalState string
}

// Validate authenticates a plugin token in one query. The token must be
// unexpired and unrevoked, its run must still be active with a current
// lease, and its plugin must be enabled and approved. The lease check makes
// a token stop working as soon as its runner stops renewing the run, without
// waiting for the sweep to record the run as lost.
func Validate(token string) (*Info, error) {
	if !strings.HasPrefix(token, models.PluginTokenPrefix) {
		return nil, ErrInvalid
	}
	db := database.GetDB()
	var row tokenRow
	err := db.Table("plugin_tokens AS t").
		Select(`t.id, t.plugin_id, t.site_id, t.run_id, t.scopes, t.expires_at, t.revoked_at, t.last_used_at, t.created_by,
			r.status AS run_status, r.lease_expires_at AS run_lease, r.job_id AS run_job_id, p.enabled, p.approval_state`).
		Joins("JOIN plugins AS p ON p.id = t.plugin_id").
		Joins("LEFT JOIN plugin_runs AS r ON r.id = t.run_id").
		Where("t.key_hash = ?", models.HashAPIKey(token)).
		Take(&row).Error
	if err != nil {
		return nil, ErrInvalid
	}
	now := time.Now()
	if row.RevokedAt != nil || (row.ExpiresAt != nil && now.After(*row.ExpiresAt)) {
		return nil, ErrInvalid
	}
	if !row.Enabled || row.ApprovalState != models.PluginApprovalApproved {
		return nil, ErrInvalid
	}
	if row.RunID == nil || row.RunStatus == nil || !models.IsActivePluginRunStatus(*row.RunStatus) {
		return nil, ErrInvalid
	}
	if row.RunLease == nil || !now.Before(*row.RunLease) {
		return nil, ErrInvalid
	}

	if row.LastUsedAt == nil || now.Sub(*row.LastUsedAt) >= lastUsedResolution {
		_ = db.Model(&models.PluginToken{}).Where("id = ?", row.ID).Update("last_used_at", now).Error
	}

	info := &Info{
		ID:       row.ID,
		PluginID: row.PluginID,
		SiteID:   row.SiteID,
		RunID:    *row.RunID,
		Scopes:   row.Scopes,
	}
	if row.RunJobID != nil {
		info.JobID = *row.RunJobID
	}
	if row.CreatedBy != nil {
		info.CreatedBy = *row.CreatedBy
	}
	return info, nil
}

type CreateInput struct {
	PluginID  string
	SiteID    string
	RunID     string
	Name      string
	Scopes    []string
	ExpiresAt *time.Time
	CreatedBy string
}

// CreateWithDB mints a run token inside the caller's transaction. The full
// key is returned exactly once; only its hash is stored.
func CreateWithDB(db *gorm.DB, input CreateInput) (*models.PluginToken, string, error) {
	if db == nil {
		return nil, "", gorm.ErrInvalidDB
	}
	if strings.TrimSpace(input.RunID) == "" {
		return nil, "", errors.New("plugin tokens must belong to a run")
	}
	fullKey, keyPrefix, keyHash, err := models.GeneratePluginToken()
	if err != nil {
		return nil, "", err
	}
	runID := input.RunID
	record := models.PluginToken{
		PluginID:  input.PluginID,
		SiteID:    input.SiteID,
		Name:      input.Name,
		KeyPrefix: keyPrefix,
		KeyHash:   keyHash,
		RunID:     &runID,
		Scopes:    input.Scopes,
		ExpiresAt: input.ExpiresAt,
		CreatedAt: time.Now(),
	}
	if createdBy := strings.TrimSpace(input.CreatedBy); createdBy != "" {
		record.CreatedBy = &createdBy
	}
	if err := db.Create(&record).Error; err != nil {
		return nil, "", err
	}
	return &record, fullKey, nil
}
