package webhooks

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

var ErrNotFound = errors.New("webhook not found")

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

func (s *Service) Metadata() Metadata {
	return Metadata{
		APIVersion:       models.WebhookAPIVersion,
		Events:           EventDefinitions(),
		PayloadModes:     []string{models.WebhookPayloadFull, models.WebhookPayloadMinimal, models.WebhookPayloadCustom},
		RetentionChoices: []int{7, 30, 90},
		Limits: map[string]int{
			"event_types":   len(eventDefinitions),
			"filter_values": 50,
			"mappings":      50,
			"headers":       20,
		},
	}
}

func (s *Service) Create(siteID, userID string, input EndpointInput) (*CreateResult, error) {
	if err := ValidateEndpointInput(&input); err != nil {
		return nil, err
	}
	secret, err := GenerateSigningSecret()
	if err != nil {
		return nil, err
	}
	ciphertext, err := appcrypto.EncryptString(secret)
	if err != nil {
		return nil, err
	}
	endpoint := models.WebhookEndpoint{
		SiteID:                  siteID,
		Name:                    input.Name,
		Description:             input.Description,
		URL:                     input.URL,
		Status:                  input.Status,
		APIVersion:              models.WebhookAPIVersion,
		PayloadMode:             input.PayloadMode,
		Filters:                 filtersToMap(input.Filters),
		PayloadMappings:         mappingsToMap(input.PayloadMappings),
		SigningSecretCiphertext: ciphertext,
		LogRetentionDays:        input.LogRetentionDays,
		CreatedBy:               valueconv.OptionalString(userID),
		UpdatedBy:               valueconv.OptionalString(userID),
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&endpoint).Error; err != nil {
			return err
		}
		if err := replaceSubscriptions(tx, endpoint.ID, input.EventTypes); err != nil {
			return err
		}
		return replaceHeaders(tx, endpoint.ID, nil, input.Headers)
	}); err != nil {
		return nil, err
	}
	view, err := s.Get(siteID, endpoint.ID.String())
	if err != nil {
		return nil, err
	}
	return &CreateResult{Endpoint: *view, SigningSecret: secret}, nil
}

func (s *Service) Update(siteID, endpointID, userID string, input EndpointInput) (*EndpointView, error) {
	if err := ValidateEndpointInput(&input); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(endpointID)
	if err != nil {
		return nil, ErrNotFound
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var endpoint models.WebhookEndpoint
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Preload("Headers").First(&endpoint, "id = ? AND site_id = ?", id, siteID).Error; err != nil {
			return err
		}
		endpoint.Name = input.Name
		endpoint.Description = input.Description
		endpoint.URL = input.URL
		endpoint.Status = input.Status
		endpoint.PayloadMode = input.PayloadMode
		endpoint.Filters = filtersToMap(input.Filters)
		endpoint.PayloadMappings = mappingsToMap(input.PayloadMappings)
		endpoint.LogRetentionDays = input.LogRetentionDays
		endpoint.UpdatedBy = valueconv.OptionalString(userID)
		if err := tx.Save(&endpoint).Error; err != nil {
			return err
		}
		if err := replaceSubscriptions(tx, endpoint.ID, input.EventTypes); err != nil {
			return err
		}
		if err := replaceHeaders(tx, endpoint.ID, endpoint.Headers, input.Headers); err != nil {
			return err
		}
		return notifyIfActive(tx, endpoint.Status)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Get(siteID, endpointID)
}

func (s *Service) Get(siteID, endpointID string) (*EndpointView, error) {
	id, err := uuid.Parse(endpointID)
	if err != nil {
		return nil, ErrNotFound
	}
	var endpoint models.WebhookEndpoint
	if err := s.db.Preload("Subscriptions").Preload("Headers").
		First(&endpoint, "id = ? AND site_id = ?", id, siteID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	summaries, err := s.health(endpoint.ID)
	if err != nil {
		return nil, err
	}
	health := summaries[endpoint.ID]
	health.LastSuccessAt = endpoint.LastSuccessAt
	health.LastFailureAt = endpoint.LastFailureAt
	view, err := endpointToView(endpoint, health)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func (s *Service) List(siteID, search, status, healthStatus string, limit, offset int) ([]EndpointView, int64, error) {
	limit, offset = pagination.Normalize(limit, offset, 20, pagination.MaxLimit)
	if status != "" && status != models.WebhookStatusActive && status != models.WebhookStatusPaused {
		return nil, 0, apperror.Invalid("status must be active or paused")
	}
	switch healthStatus {
	case "", "never_used", "healthy", "degraded", "failing":
	default:
		return nil, 0, apperror.Invalid("health must be never_used, healthy, degraded, or failing")
	}
	query := s.db.Model(&models.WebhookEndpoint{}).Where("site_id = ?", siteID)
	if search = strings.TrimSpace(search); search != "" {
		query = query.Where("name ILIKE ? OR description ILIKE ?", "%"+search+"%", "%"+search+"%")
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var endpoints []models.WebhookEndpoint
	listQuery := query.Preload("Subscriptions").Preload("Headers").Order("created_at DESC")
	if healthStatus == "" {
		listQuery = listQuery.Limit(limit).Offset(offset)
	}
	if err := listQuery.Find(&endpoints).Error; err != nil {
		return nil, 0, err
	}
	endpointIDs := make([]uuid.UUID, len(endpoints))
	for i := range endpoints {
		endpointIDs[i] = endpoints[i].ID
	}
	summaries, err := s.health(endpointIDs...)
	if err != nil {
		return nil, 0, err
	}
	views := make([]EndpointView, 0, len(endpoints))
	for _, endpoint := range endpoints {
		health := summaries[endpoint.ID]
		health.LastSuccessAt = endpoint.LastSuccessAt
		health.LastFailureAt = endpoint.LastFailureAt
		view, err := endpointToView(endpoint, health)
		if err != nil {
			return nil, 0, err
		}
		if healthStatus == "" || health.Status == healthStatus {
			views = append(views, view)
		}
	}
	if healthStatus != "" {
		total := int64(len(views))
		if offset >= len(views) {
			return []EndpointView{}, total, nil
		}
		end := min(offset+limit, len(views))
		return views[offset:end], total, nil
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	return views, total, nil
}

func (s *Service) Delete(siteID, endpointID string) error {
	result := s.db.Where("site_id = ? AND id = ?", siteID, endpointID).Delete(&models.WebhookEndpoint{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) SetStatus(siteID, endpointID, status, userID string) (*EndpointView, error) {
	if status != models.WebhookStatusActive && status != models.WebhookStatusPaused {
		return nil, apperror.Invalid("invalid webhook status")
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.WebhookEndpoint{}).
			Where("site_id = ? AND id = ?", siteID, endpointID).
			Updates(map[string]interface{}{"status": status, "updated_by": valueconv.OptionalString(userID), "updated_at": time.Now()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrNotFound
		}
		return notifyIfActive(tx, status)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(siteID, endpointID)
}

func (s *Service) RotateSecret(siteID, endpointID, userID string) (*RotationResult, error) {
	secret, err := GenerateSigningSecret()
	if err != nil {
		return nil, err
	}
	ciphertext, err := appcrypto.EncryptString(secret)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(3 * time.Hour)
	result := s.db.Model(&models.WebhookEndpoint{}).
		Where("site_id = ? AND id = ?", siteID, endpointID).
		Updates(map[string]interface{}{
			"previous_signing_secret_ciphertext": gorm.Expr("signing_secret_ciphertext"),
			"previous_secret_expires_at":         expiresAt,
			"signing_secret_ciphertext":          ciphertext,
			"updated_by":                         valueconv.OptionalString(userID),
			"updated_at":                         now,
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return &RotationResult{SigningSecret: secret, RotatedAt: now, PreviousSecretValidUntil: expiresAt}, nil
}

func (s *Service) SiteStats(siteID string) (SiteStats, error) {
	var result SiteStats
	if err := s.db.Model(&models.WebhookEndpoint{}).
		Where("site_id = ? AND status = ?", siteID, models.WebhookStatusActive).
		Count(&result.ActiveEndpoints).Error; err != nil {
		return result, err
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	type aggregate struct {
		Total     int64
		Succeeded int64
	}
	var agg aggregate
	if err := s.db.Table("webhook_deliveries wd").
		Select("COUNT(*) AS total, COUNT(*) FILTER (WHERE wd.status = ?) AS succeeded", models.WebhookDeliverySucceeded).
		Joins("JOIN webhook_endpoints we ON we.id = wd.webhook_endpoint_id").
		Joins("JOIN webhook_outbox_events wo ON wo.id = wd.webhook_outbox_event_id").
		Where("we.site_id = ? AND wd.created_at >= ? AND wo.is_test = FALSE AND wd.status IN ?", siteID, cutoff,
			[]string{models.WebhookDeliverySucceeded, models.WebhookDeliveryFailed}).
		Scan(&agg).Error; err != nil {
		return result, err
	}
	result.Deliveries24H = agg.Total
	if agg.Total > 0 {
		result.SuccessRate = float64(agg.Succeeded) / float64(agg.Total) * 100
	}
	if err := s.db.Table("webhook_deliveries wd").
		Joins("JOIN webhook_endpoints we ON we.id = wd.webhook_endpoint_id").
		Joins("JOIN webhook_outbox_events wo ON wo.id = wd.webhook_outbox_event_id").
		Where("we.site_id = ? AND wo.is_test = FALSE AND wd.status IN ?", siteID, []string{models.WebhookDeliveryPending, models.WebhookDeliveryProcessing}).
		Count(&result.PendingCount).Error; err != nil {
		return result, err
	}
	return result, nil
}

// healthSampleSize is how many completed deliveries decide an endpoint's status.
const healthSampleSize = 20

// health summarizes the endpoints in two queries, however many there are.
// Every requested endpoint has an entry in the result.
func (s *Service) health(endpointIDs ...uuid.UUID) (map[uuid.UUID]HealthSummary, error) {
	result := make(map[uuid.UUID]HealthSummary, len(endpointIDs))
	for _, id := range endpointIDs {
		result[id] = HealthSummary{Status: "never_used"}
	}
	if len(endpointIDs) == 0 {
		return result, nil
	}
	now := time.Now()
	cutoff := now.Add(-24 * time.Hour)
	completedStatuses := []string{models.WebhookDeliverySucceeded, models.WebhookDeliveryFailed}
	openStatuses := []string{models.WebhookDeliveryPending, models.WebhookDeliveryProcessing}

	var totals []struct {
		EndpointID      uuid.UUID
		Total           int64
		Succeeded       int64
		Pending         int64
		OldestPendingAt *time.Time
	}
	if err := s.db.Table("webhook_deliveries wd").
		Select(`wd.webhook_endpoint_id AS endpoint_id,
			COUNT(*) FILTER (WHERE wd.created_at >= ? AND wd.status IN ?) AS total,
			COUNT(*) FILTER (WHERE wd.created_at >= ? AND wd.status = ?) AS succeeded,
			COUNT(*) FILTER (WHERE wd.status IN ?) AS pending,
			MIN(wd.created_at) FILTER (WHERE wd.status IN ?) AS oldest_pending_at`,
			cutoff, completedStatuses, cutoff, models.WebhookDeliverySucceeded, openStatuses, openStatuses).
		Joins("JOIN webhook_outbox_events wo ON wo.id = wd.webhook_outbox_event_id").
		Where("wd.webhook_endpoint_id IN ? AND wo.is_test = FALSE", endpointIDs).
		Where("wd.created_at >= ? OR wd.status IN ?", cutoff, openStatuses).
		Group("wd.webhook_endpoint_id").Scan(&totals).Error; err != nil {
		return nil, err
	}
	for _, row := range totals {
		summary := result[row.EndpointID]
		summary.Deliveries24H = row.Total
		if row.Total > 0 {
			summary.SuccessRate = float64(row.Succeeded) / float64(row.Total) * 100
		}
		summary.PendingCount = row.Pending
		summary.OldestPendingAt = row.OldestPendingAt
		result[row.EndpointID] = summary
	}

	// The most recent completed deliveries of each endpoint, newest first.
	var recent []struct {
		EndpointID uuid.UUID
		Status     string
	}
	if err := s.db.Raw(`
		SELECT we.id AS endpoint_id, latest.status
		FROM webhook_endpoints we
		CROSS JOIN LATERAL (
			SELECT wd.status, COALESCE(wd.failed_at, wd.succeeded_at) AS completed_at
			FROM webhook_deliveries wd
			JOIN webhook_outbox_events wo ON wo.id = wd.webhook_outbox_event_id AND wo.is_test = FALSE
			WHERE wd.webhook_endpoint_id = we.id AND wd.status IN ?
			ORDER BY completed_at DESC
			LIMIT ?
		) latest
		WHERE we.id IN ?
		ORDER BY we.id, latest.completed_at DESC`, completedStatuses, healthSampleSize, endpointIDs).
		Scan(&recent).Error; err != nil {
		return nil, err
	}
	completed := make(map[uuid.UUID][]string, len(endpointIDs))
	for _, row := range recent {
		completed[row.EndpointID] = append(completed[row.EndpointID], row.Status)
	}
	for id, statuses := range completed {
		summary := result[id]
		summary.ConsecutiveFailures = leadingFailures(statuses)
		summary.Status = deriveHealthStatus(statuses, summary.PendingCount, summary.OldestPendingAt, now)
		result[id] = summary
	}
	return result, nil
}

// leadingFailures counts the failures since the last success.
func leadingFailures(completed []string) int {
	for i, status := range completed {
		if status != models.WebhookDeliveryFailed {
			return i
		}
	}
	return len(completed)
}

func deriveHealthStatus(completed []string, pending int64, oldestPending *time.Time, now time.Time) string {
	if len(completed) == 0 {
		return "never_used"
	}
	successes := 0
	for _, status := range completed {
		if status == models.WebhookDeliverySucceeded {
			successes++
		}
	}
	consecutiveFailures := leadingFailures(completed)
	successRate := float64(successes) / float64(len(completed)) * 100
	if consecutiveFailures >= 3 || successRate < 90 {
		return "failing"
	}
	if pending > 0 || successRate < 95 ||
		(oldestPending != nil && now.Sub(*oldestPending) > time.Minute) {
		return "degraded"
	}
	return "healthy"
}

func endpointToView(endpoint models.WebhookEndpoint, health HealthSummary) (EndpointView, error) {
	eventTypes := make([]string, 0, len(endpoint.Subscriptions))
	for _, subscription := range endpoint.Subscriptions {
		eventTypes = append(eventTypes, subscription.EventType)
	}
	headers := make([]HeaderView, 0, len(endpoint.Headers))
	for _, header := range endpoint.Headers {
		view := HeaderView{Name: header.Name, IsSecret: header.IsSecret}
		if !header.IsSecret {
			value, err := appcrypto.DecryptString(header.ValueCiphertext)
			if err != nil {
				return EndpointView{}, err
			}
			view.Value = &value
		}
		headers = append(headers, view)
	}
	return EndpointView{
		ID:                      endpoint.ID.String(),
		SiteID:                  endpoint.SiteID,
		Name:                    endpoint.Name,
		Description:             endpoint.Description,
		URL:                     endpoint.URL,
		Status:                  endpoint.Status,
		APIVersion:              endpoint.APIVersion,
		EventTypes:              uniqueSorted(eventTypes),
		Filters:                 decodeFilters(endpoint.Filters),
		PayloadMode:             endpoint.PayloadMode,
		PayloadMappings:         decodeMappings(endpoint.PayloadMappings),
		Headers:                 headers,
		LogRetentionDays:        endpoint.LogRetentionDays,
		PreviousSecretExpiresAt: endpoint.PreviousSecretExpiresAt,
		LastSuccessAt:           endpoint.LastSuccessAt,
		LastFailureAt:           endpoint.LastFailureAt,
		Health:                  health,
		CreatedAt:               endpoint.CreatedAt,
		UpdatedAt:               endpoint.UpdatedAt,
	}, nil
}

func replaceSubscriptions(tx *gorm.DB, endpointID uuid.UUID, eventTypes []string) error {
	if err := tx.Where("webhook_endpoint_id = ?", endpointID).Delete(&models.WebhookEventSubscription{}).Error; err != nil {
		return err
	}
	rows := make([]models.WebhookEventSubscription, 0, len(eventTypes))
	for _, eventType := range eventTypes {
		rows = append(rows, models.WebhookEventSubscription{WebhookEndpointID: endpointID, EventType: eventType})
	}
	return tx.Create(&rows).Error
}

func replaceHeaders(tx *gorm.DB, endpointID uuid.UUID, existing []models.WebhookHeader, inputs []HeaderInput) error {
	existingByName := make(map[string]models.WebhookHeader, len(existing))
	for _, header := range existing {
		existingByName[header.Name] = header
	}
	if err := tx.Where("webhook_endpoint_id = ?", endpointID).Delete(&models.WebhookHeader{}).Error; err != nil {
		return err
	}
	rows := make([]models.WebhookHeader, 0, len(inputs))
	for _, input := range inputs {
		value := ""
		if input.Value != nil {
			value = *input.Value
		} else if old, ok := existingByName[input.Name]; ok && old.IsSecret && input.IsSecret {
			rows = append(rows, models.WebhookHeader{
				WebhookEndpointID: endpointID,
				Name:              input.Name, ValueCiphertext: old.ValueCiphertext, IsSecret: true,
			})
			continue
		} else {
			return apperror.Invalidf("value is required for header %q", input.Name)
		}
		ciphertext, err := appcrypto.EncryptString(value)
		if err != nil {
			return err
		}
		rows = append(rows, models.WebhookHeader{
			WebhookEndpointID: endpointID,
			Name:              input.Name, ValueCiphertext: ciphertext, IsSecret: input.IsSecret,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

func GenerateSigningSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(raw), nil
}

type headerSnapshot struct {
	Values      map[string]string `json:"values"`
	SecretNames []string          `json:"secret_names,omitempty"`
}

func encodeHeaders(headers map[string]string, secretNames []string) (string, error) {
	encoded, err := json.Marshal(headerSnapshot{Values: headers, SecretNames: uniqueSorted(secretNames)})
	if err != nil {
		return "", err
	}
	return appcrypto.EncryptString(string(encoded))
}

func decodeHeaders(ciphertext string) (map[string]string, map[string]bool, error) {
	raw, err := appcrypto.DecryptString(ciphertext)
	if err != nil {
		return nil, nil, err
	}
	if raw == "" {
		return map[string]string{}, map[string]bool{}, nil
	}
	var snapshot headerSnapshot
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
		return nil, nil, err
	}
	if snapshot.Values == nil {
		snapshot.Values = map[string]string{}
	}
	secrets := make(map[string]bool, len(snapshot.SecretNames))
	for _, name := range snapshot.SecretNames {
		secrets[strings.ToLower(name)] = true
	}
	return snapshot.Values, secrets, nil
}
