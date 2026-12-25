package admin

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
)

const maxUsageIDs = 100

// Error codes for a delete the role may not make while something is in use.
const (
	errCodeAssetInUse   = "asset_in_use"
	errCodeContentInUse = "content_in_use"
)

func (h *Handler) ListAuthors(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	query := r.URL.Query()
	limit, offset := pagination.Parse(query, 50, pagination.MaxLimit)
	authors, total, err := h.contentService(r).ListAuthors(site.ID, query.Get("search"), limit, offset)
	if err != nil {
		response.InternalError(w, "Failed to fetch authors")
		return
	}
	response.Paginated(w, authors, total, limit, offset)
}

// GetAssetUsage reports the entries that use the assets in the ids query
// parameter. A role that may not read content learns only how many there are.
func (h *Handler) GetAssetUsage(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	ids, ok := usageIDs(w, r)
	if !ok {
		return
	}
	usage, err := h.contentService(r).AssetUsage(site.ID, ids)
	if err == nil && !middleware.HasPermission(currentRole(r), middleware.PermViewContent) {
		usage.Entries = []services.UsageEntry{}
	}
	writeUsage(w, usage, err)
}

// GetContentUsage reports the entries that point at the entries in the ids
// query parameter.
func (h *Handler) GetContentUsage(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	ids, ok := usageIDs(w, r)
	if !ok {
		return
	}
	usage, err := h.contentService(r).EntryUsage(site.ID, ids)
	writeUsage(w, usage, err)
}

// usageIDs reads the ids query parameter, or answers the request when it is
// not a usable list.
func usageIDs(w http.ResponseWriter, r *http.Request) ([]uuid.UUID, bool) {
	ids := []uuid.UUID{}
	for _, raw := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			response.ValidationError(w, "ids must be a comma-separated list of ids", nil)
			return nil, false
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > maxUsageIDs {
		response.ValidationError(w, "ids must name between 1 and 100 items", nil)
		return nil, false
	}
	return ids, true
}

func writeUsage(w http.ResponseWriter, usage *services.Usage, err error) {
	if err != nil {
		response.InternalError(w, "Failed to look up usage")
		return
	}
	response.JSON(w, http.StatusOK, usage)
}

// writeInUse answers a deletion refused because something is in use, and
// reports whether err was that.
func writeInUse(w http.ResponseWriter, err error, code, message string) bool {
	var inUse *services.InUseError
	if !errors.As(err, &inUse) {
		return false
	}
	response.ErrorWithDetails(w, http.StatusForbidden, code, message, map[string]interface{}{
		"used_ids": inUse.Usage.UsedIDs, "total": inUse.Usage.Total,
	})
	return true
}

// assetDeletionService deletes for the caller. A role without
// assets:delete_in_use can delete only assets no entry uses.
func (h *Handler) assetDeletionService(r *http.Request) *services.AssetDeletionService {
	service := services.NewAssetDeletionService(h.db.WithContext(r.Context()), GetStorageClient).
		WithWebhookEvents(webhookEventContext(r))
	if middleware.HasPermission(currentRole(r), middleware.PermDeleteUsedAssets) {
		return service
	}
	return service.KeepingUsed()
}

func writeAssetDeletionError(w http.ResponseWriter, err error, message string) {
	if !writeInUse(w, err, errCodeAssetInUse, "Your role cannot delete an asset that content uses") {
		response.InternalError(w, message)
	}
}
