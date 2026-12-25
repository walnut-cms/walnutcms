package admin

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// GetSiteAnalytics returns the site's activity and public API usage summary.
// range is 7, 30 (default), or 90 days; tz is an IANA zone used for day
// boundaries (default UTC).
func (h *Handler) GetSiteAnalytics(w http.ResponseWriter, r *http.Request) {
	rangeDays := 30
	if value := r.URL.Query().Get("range"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			response.BadRequest(w, services.ErrInvalidAnalyticsRange.Error())
			return
		}
		rangeDays = parsed
	}
	location := services.AnalyticsLocation(r.URL.Query().Get("tz"))
	result, err := services.GetSiteAnalytics(h.db.WithContext(r.Context()), chi.URLParam(r, "site"), rangeDays, location)
	if errors.Is(err, services.ErrInvalidAnalyticsRange) {
		response.BadRequest(w, err.Error())
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "Site analytics failed", "event", "site_analytics_failed", "site", chi.URLParam(r, "site"), "error", err)
		response.InternalError(w, "Failed to load analytics")
		return
	}
	response.JSON(w, http.StatusOK, result)
}
