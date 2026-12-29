package admin

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// UpdateSiteEmailRequest picks how a site sends email. The provider settings
// are read only when UseOwn is true; switching to the system email keeps the
// stored ones.
type UpdateSiteEmailRequest struct {
	UseOwn *bool `json:"use_own"`
	UpdateEmailPluginConfigRequest
}

func (h *Handler) managedSite(w http.ResponseWriter, r *http.Request) (*models.Site, *plugins.Manager, bool) {
	var site models.Site
	if err := h.db.WithContext(r.Context()).First(&site, "id = ?", chi.URLParam(r, "id")).Error; err != nil {
		response.NotFound(w, "Site")
		return nil, nil, false
	}
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return nil, nil, false
	}
	return &site, manager, true
}

func (h *Handler) GetSiteEmail(w http.ResponseWriter, r *http.Request) {
	site, manager, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	h.writeSiteEmail(w, r, manager, site.ID)
}

func (h *Handler) writeSiteEmail(w http.ResponseWriter, r *http.Request, manager *plugins.Manager, siteID string) {
	settings, err := services.LoadSiteEmailSettings(h.db.WithContext(r.Context()), manager, siteID)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to load the site's email settings")
		return
	}
	response.JSON(w, http.StatusOK, settings)
}

func (h *Handler) UpdateSiteEmail(w http.ResponseWriter, r *http.Request) {
	site, manager, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	var req UpdateSiteEmailRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if req.UseOwn == nil {
		response.ValidationError(w, "use_own is required", nil)
		return
	}

	var public map[string]interface{}
	var secrets map[string]string
	if *req.UseOwn {
		if req.Provider = strings.TrimSpace(req.Provider); req.Provider == "" {
			current, err := manager.SiteEmail(site.ID)
			if err != nil {
				response.ServiceError(w, r, err, "Failed to load the site's email settings")
				return
			}
			req.Provider = plugins.EmailProviderOf(current.Config)
		}
		public, secrets = req.settings()
	}
	if err := manager.UpdateSiteEmail(site.ID, *req.UseOwn, public, secrets); err != nil {
		switch {
		case errors.Is(err, plugins.ErrEmailPluginOff):
			response.Error(w, http.StatusConflict, "email_plugin_off", "Turn on the email plugin before giving a site its own email")
		case writePluginConfigError(w, err):
		default:
			response.ServiceError(w, r, err, "Failed to update the site's email settings")
		}
		return
	}
	h.writeSiteEmail(w, r, manager, site.ID)
}

func (h *Handler) TestSiteEmail(w http.ResponseWriter, r *http.Request) {
	site, _, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	user, ok := h.emailTester(w, r)
	if !ok {
		return
	}
	writeEmailTestResult(w, r, user.Email, services.SendSiteEmailTest(r.Context(), site, user))
}

// writeEmailTestResult reports a test the provider refused with its reason,
// so the person can fix the setup. It is not a gateway error because proxies
// replace the body of those.
func writeEmailTestResult(w http.ResponseWriter, r *http.Request, recipient string, err error) {
	var testErr *services.EmailTestError
	switch {
	case err == nil:
		response.JSON(w, http.StatusOK, map[string]string{"sent_to": recipient})
	case errors.Is(err, plugins.ErrUnavailable):
		response.Error(w, http.StatusConflict, "email_plugin_off", "Turn on the email plugin to send email")
	case errors.As(err, &testErr):
		slog.WarnContext(r.Context(), "Test email was not sent", "error", err)
		response.Error(w, http.StatusUnprocessableEntity, "email_not_sent", testErr.Error())
	default:
		response.ServiceError(w, r, err, "Failed to send the test email")
	}
}

func (h *Handler) GetFormEmailOptions(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	options, err := services.LoadFormEmailOptions(h.db.WithContext(r.Context()), site.ID)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to load the form email options")
		return
	}
	response.JSON(w, http.StatusOK, options)
}

// PreviewFormEmail renders one of a form's emails as it is being edited, with
// sample answers.
func (h *Handler) PreviewFormEmail(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var draft services.FormEmailDraft
	if !httprequest.DecodeJSON(w, r, &draft) {
		return
	}
	user, ok := h.emailTester(w, r)
	if !ok {
		return
	}
	rendered, err := services.RenderFormEmailDraft(h.db.WithContext(r.Context()), site.ID, &draft, user)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to render the email")
		return
	}
	response.JSON(w, http.StatusOK, rendered)
}

// TestFormEmail sends one of a form's emails, as it is being edited, to the
// signed-in user only.
func (h *Handler) TestFormEmail(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var draft services.FormEmailDraft
	if !httprequest.DecodeJSON(w, r, &draft) {
		return
	}
	user, ok := h.emailTester(w, r)
	if !ok {
		return
	}
	writeEmailTestResult(w, r, user.Email, services.SendFormEmailTest(r.Context(), h.db.WithContext(r.Context()), site, &draft, user))
}

// emailTester loads the signed-in user, who stands in for the visitor and is
// the only one a test email goes to.
func (h *Handler) emailTester(w http.ResponseWriter, r *http.Request) (*models.User, bool) {
	var user models.User
	if err := h.db.WithContext(r.Context()).First(&user, "id = ?", middleware.GetUser(r.Context()).ID).Error; err != nil {
		response.InternalError(w, "Failed to load your account")
		return nil, false
	}
	return &user, true
}
