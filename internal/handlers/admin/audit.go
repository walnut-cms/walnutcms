package admin

import (
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// GetAuditLogs returns the site-scoped audit trail, newest first, with optional
// action / entity-type filters and free-text search.
//
// Callers need audit:view_own or audit:view_all. view_all returns the full site
// trail; view_own alone is forced to the authenticated user's events.
func (h *Handler) GetAuditLogs(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}

	role := user.Role
	if siteAccess := middleware.GetSiteAccess(r.Context()); siteAccess != nil && siteAccess.Role != "" {
		role = siteAccess.Role
	}

	canViewAll := middleware.HasPermission(role, middleware.PermViewAllAudit)
	canViewOwn := middleware.HasPermission(role, middleware.PermViewOwnAudit)
	if !canViewAll && !canViewOwn {
		response.Forbidden(w, "You don't have permission to perform this action")
		return
	}

	q := r.URL.Query()
	action := q.Get("action")
	entityType := q.Get("entity_type")
	search := q.Get("search")

	limit, offset := pagination.Parse(r.URL.Query(), 50, 200)

	userID := ""
	if !canViewAll {
		userID = user.ID
	}

	logs, total, err := services.NewAuditService().GetLogsFiltered(services.AuditLogFilters{
		SiteID:     site.ID,
		UserID:     userID,
		Action:     action,
		EntityType: entityType,
		Search:     search,
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		response.InternalError(w, "Failed to fetch audit logs")
		return
	}

	response.Paginated(w, logs, total, limit, offset)
}
