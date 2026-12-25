package services

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
)

type AuditService struct{}

func NewAuditService() *AuditService {
	return &AuditService{}
}

type AuditLogFilters struct {
	SiteID     string
	UserID     string
	Action     string
	EntityType string
	Search     string
	Limit      int
	Offset     int
}

func (s *AuditService) Log(userID, action, entityType, entityID, siteID string, oldValues, newValues map[string]interface{}, ipAddress, userAgent string) error {
	event := &models.AuditLog{
		ID:         uuid.NewString(),
		CreatedAt:  time.Now().UTC(),
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		IPAddress:  ipAddress,
		UserAgent:  userAgent,
	}

	if userID != "" {
		event.UserID = &userID
	}

	if siteID != "" {
		event.SiteID = &siteID
	}

	if oldValues != nil {
		event.OldValues = models.JSONValue{Data: oldValues}
	}

	if newValues != nil {
		event.NewValues = models.JSONValue{Data: newValues}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := persistAuditEvent(ctx, event); err != nil {
		if queueErr := queueAuditEvent(event); queueErr != nil {
			observability.Default.AuditLost.Inc()
			slog.Error("Audit event lost", "event", "audit_event_lost", "event_id", event.ID, "action", action, "entity_type", entityType, "database_reason", auditFailureKind(err), "spool_reason", auditFailureKind(queueErr))
			return errors.Join(err, queueErr)
		}
		observability.Default.AuditQueued.Inc()
		slog.Warn("Audit event queued for retry", "event", "audit_event_queued", "event_id", event.ID, "action", action, "entity_type", entityType, "reason", auditFailureKind(err))
	}
	return nil
}

// GetLogsFiltered returns audit logs matching the supplied scope and filters.
// UserID is an authorization boundary for callers without audit:view_all and must
// be applied in the query rather than filtering an already-loaded page in memory.
func (s *AuditService) GetLogsFiltered(filters AuditLogFilters) ([]models.AuditLog, int64, error) {
	var logs []models.AuditLog
	var total int64

	query := database.DB.Model(&models.AuditLog{})

	if filters.SiteID != "" {
		query = query.Where("site_id = ?", filters.SiteID)
	}
	if filters.UserID != "" {
		query = query.Where("user_id = ?", filters.UserID)
	}
	if filters.Action != "" {
		query = query.Where("action = ?", filters.Action)
	}
	if filters.EntityType != "" {
		query = query.Where("entity_type = ?", filters.EntityType)
	}
	if filters.Search != "" {
		like := "%" + filters.Search + "%"
		// A bulk change has no single target; its values list them.
		query = query.Where(
			"action ILIKE ? OR entity_type ILIKE ? OR entity_id ILIKE ? OR new_values->>'entity_ids' ILIKE ?",
			like, like, like, like,
		)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.
		Preload("User").
		Order("created_at DESC").
		Offset(filters.Offset).
		Limit(filters.Limit).
		Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	return logs, total, nil
}

func (s *AuditService) LogUserLogin(userID, ipAddress, userAgent string) {
	s.Log(userID, models.AuditActionLogin, "user", userID, "", nil, nil, ipAddress, userAgent)
}
