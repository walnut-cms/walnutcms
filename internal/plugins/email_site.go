package plugins

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// siteEmailUseOwn is the site-scoped setting that picks the site's own email
// setup over the system one. The rest of the settings stay stored while it is
// off, so switching back needs no keys.
const siteEmailUseOwn = "use_own"

// ErrEmailPluginOff means a site cannot use its own email setup yet, because
// the email plugin that would send it is not running.
var ErrEmailPluginOff = errors.New("the email plugin is not running")

// SiteEmail describes how a site sends email.
type SiteEmail struct {
	// Available is false while the email plugin is off, which stops every
	// site's email.
	Available       bool   `json:"available"`
	UseOwn          bool   `json:"use_own"`
	SystemFromEmail string `json:"system_from_email"`
	// Config is the site's own setup, in the same shape as the plugin's.
	Config       map[string]interface{} `json:"config"`
	ConfigStatus ConfigStatus           `json:"config_status"`
	UpdatedAt    *time.Time             `json:"-"`
}

// cachedSiteEmail keeps a site's provider client between messages. It is
// rebuilt when the stored settings change.
type cachedSiteEmail struct {
	updatedAt time.Time
	runtime   *emailRuntimeConfig
}

func siteUsesOwnEmail(record *models.PluginConfig) bool {
	own, _ := record.ConfigJSON[siteEmailUseOwn].(bool)
	return own
}

// siteEmailRuntime returns the site's own email setup, or nil when the site
// sends through the system one.
func (m *Manager) siteEmailRuntime(ctx context.Context, siteID string) (*emailRuntimeConfig, error) {
	record, err := m.loadScopedConfig(EmailPluginID, models.PluginScopeSite, siteID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the site's email settings: %w", err)
	}
	if !siteUsesOwnEmail(record) {
		return nil, nil
	}
	if cached, ok := m.siteEmail.Load(siteID); ok {
		if entry := cached.(cachedSiteEmail); entry.updatedAt.Equal(record.UpdatedAt) {
			return entry.runtime, nil
		}
	}
	secrets, err := m.decryptConfigSecrets(record.SecretJSONEncrypted)
	if err != nil {
		return nil, fmt.Errorf("decrypt the site's email settings: %w", err)
	}
	runtime, err := NewEmailPlugin().newRuntime(ctx, GlobalConfig{Public: record.ConfigJSON, Secrets: secrets})
	if err != nil {
		return nil, fmt.Errorf("the site's email settings do not work: %w", err)
	}
	m.siteEmail.Store(siteID, cachedSiteEmail{updatedAt: record.UpdatedAt, runtime: runtime})
	return runtime, nil
}

// SiteEmail returns how siteID sends email. Stored credentials are reported
// as configured, never returned.
func (m *Manager) SiteEmail(siteID string) (*SiteEmail, error) {
	system, _, err := m.loadGlobalConfig(EmailPluginID)
	if err != nil && !IsRuntimeFault(err) {
		return nil, err
	}
	detail := &SiteEmail{
		Available:       m.IsEmailConfigured(),
		SystemFromEmail: publicSetting(GlobalConfig{Public: system}, "from_email"),
	}

	config := GlobalConfig{}
	record, err := m.loadScopedConfig(EmailPluginID, models.PluginScopeSite, siteID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
	case err != nil:
		return nil, err
	default:
		detail.UseOwn = siteUsesOwnEmail(record)
		detail.UpdatedAt = &record.UpdatedAt
		config.Public = record.ConfigJSON
		if config.Secrets, err = m.decryptConfigSecrets(record.SecretJSONEncrypted); err != nil {
			return nil, fmt.Errorf("decrypt the site's email settings: %w", err)
		}
	}
	plugin := NewEmailPlugin()
	detail.Config = plugin.Detail(config)
	detail.ConfigStatus = plugin.ConfigStatus(config)
	return detail, nil
}

// FromEmail is the address the site's email comes from now.
func (s *SiteEmail) FromEmail() string {
	if !s.UseOwn {
		return s.SystemFromEmail
	}
	address, _ := s.Config["from_email"].(string)
	return address
}

// UpdateSiteEmail merges the settings into the site's stored ones; a blank
// secret keeps the stored one. A site can switch to its own setup only while
// the email plugin runs and with complete settings.
func (m *Manager) UpdateSiteEmail(siteID string, useOwn bool, public map[string]interface{}, secrets map[string]string) error {
	if useOwn && !m.IsEmailConfigured() {
		current, err := m.SiteEmail(siteID)
		if err != nil {
			return err
		}
		if !current.UseOwn {
			return ErrEmailPluginOff
		}
	}
	values := map[string]interface{}{siteEmailUseOwn: useOwn}
	for key, value := range public {
		values[key] = value
	}
	return m.mergeConfig(EmailPluginID, models.PluginScopeSite, siteID, values, secrets, func(config GlobalConfig) error {
		if useOwn {
			return m.checkConfig(EmailPluginID, config)
		}
		return m.validateConfig(EmailPluginID, config)
	})
}

func ownEmailSites() ([]SiteRef, error) {
	var sites []SiteRef
	err := database.DB.Model(&models.Site{}).
		Select("sites.id, sites.name").
		Joins("JOIN plugin_configs ON plugin_configs.scope_id = sites.id").
		Where("plugin_configs.plugin_id = ? AND plugin_configs.scope_type = ? AND plugin_configs.config_json->>? = 'true'",
			EmailPluginID, string(models.PluginScopeSite), siteEmailUseOwn).
		Order("sites.name").Scan(&sites).Error
	return sites, err
}
