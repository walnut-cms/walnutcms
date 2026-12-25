package admin

import (
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// auditLog suppresses the generic fallback only after the detailed event reaches
// PostgreSQL or the durable retry store. The service reports storage failures.
func auditLog(r *http.Request, action, entityType, entityID, siteID string, oldValues, newValues map[string]interface{}) {
	userID := ""
	if user := middleware.GetUser(r.Context()); user != nil {
		userID = user.ID
	}
	err := services.NewAuditService().Log(
		userID, action, entityType, entityID, siteID,
		oldValues, newValues,
		clientip.FromRequest(r), r.UserAgent(),
	)
	if err == nil {
		middleware.MarkMutationAuditRecorded(r.Context())
	}
}
