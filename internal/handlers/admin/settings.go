package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func (h *Handler) GetSettings(w http.ResponseWriter, r *http.Request) {
	var settings []models.Setting
	if err := h.db.Order("key").Find(&settings).Error; err != nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch settings")
		return
	}

	result := make(map[string]interface{})
	for _, s := range settings {
		result[s.Key] = s.Value.Data
	}
	for key, value := range settingDefaults {
		if _, ok := result[key]; !ok {
			result[key] = value
		}
	}

	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) GetPublicSettings(w http.ResponseWriter, r *http.Request) {
	publicKeys := []string{
		"registration_enabled",
		"require_email_verification",
		"require_admin_approval",
		"site_name",
	}

	var settings []models.Setting
	if err := h.db.Where("key IN ?", publicKeys).Find(&settings).Error; err != nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch settings")
		return
	}

	result := make(map[string]interface{})
	for _, s := range settings {
		result[s.Key] = s.Value.Data
	}

	if _, ok := result["registration_enabled"]; !ok {
		result["registration_enabled"] = true
	}
	if _, ok := result["site_name"]; !ok {
		result["site_name"] = "WalnutCMS"
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

type UpdateSettingRequest struct {
	Value interface{} `json:"value"`
}

func (h *Handler) UpdateSetting(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		response.Error(w, http.StatusBadRequest, "validation_error", "Setting key is required")
		return
	}

	var req UpdateSettingRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	normalized, err := normalizeSettingsPayload(map[string]interface{}{key: req.Value})
	if err != nil {
		response.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
		return
	}
	value := normalized[key]

	user := middleware.GetUser(r.Context())
	userID := ""
	if user != nil {
		userID = user.ID
	}

	settingsService := services.GetSettings()
	if err := settingsService.Set(key, value, userID); err != nil {
		writeSettingsSaveError(w, err, "Failed to update setting")
		return
	}

	auditLog(r, models.AuditActionUpdate, "setting", key, "", nil, map[string]interface{}{"value": value})

	response.JSON(w, http.StatusOK, map[string]interface{}{
		"key":   key,
		"value": value,
	})
}

func (h *Handler) UpdateMultipleSettings(w http.ResponseWriter, r *http.Request) {
	var req map[string]interface{}
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	normalized, err := normalizeSettingsPayload(req)
	if err != nil {
		response.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
		return
	}

	user := middleware.GetUser(r.Context())
	userID := ""
	if user != nil {
		userID = user.ID
	}

	settingsService := services.GetSettings()
	if err := settingsService.SetMany(normalized, userID); err != nil {
		writeSettingsSaveError(w, err, "Failed to update settings")
		return
	}
	for key, value := range normalized {
		auditLog(r, models.AuditActionUpdate, "setting", key, "", nil, map[string]interface{}{"value": value})
	}

	response.JSON(w, http.StatusOK, map[string]string{"message": "Settings updated successfully"})
}

func writeSettingsSaveError(w http.ResponseWriter, err error, fallback string) {
	if errors.Is(err, services.ErrLastUsableSuperAdmin) {
		response.Error(w, http.StatusUnprocessableEntity, "validation_error",
			"No super admin would be able to sign in. Verify and approve a super admin account first.")
		return
	}
	response.Error(w, http.StatusInternalServerError, "server_error", fallback)
}

// settingRule validates one setting value and returns the form to store.
type settingRule func(value interface{}) (interface{}, error)

// settingRules is the set of settings the admin API may write, with the rule
// for each. Restricting writes to known keys prevents the settings table from
// being polluted with arbitrary attacker-controlled keys.
var settingRules = map[string]settingRule{
	"agent_access_enabled":          boolSetting("agent_access_enabled"),
	"allowed_origins":               normalizeAllowedOrigins,
	"audit_log_retention_days":      validateAuditLogRetention,
	"api_usage_retention_days":      intInRange("api_usage_retention_days", services.MinAPIUsageRetentionDays, services.MaxAPIUsageRetentionDays),
	"default_user_role":             validateDefaultUserRole,
	"email_outbox_retention_days":   intInRange("email_outbox_retention_days", services.MinEmailOutboxRetentionDays, services.MaxEmailOutboxRetentionDays),
	"max_upload_size_mb":            intInRange("max_upload_size_mb", minUploadSizeMB, maxUploadSizeMB),
	"registration_enabled":          boolSetting("registration_enabled"),
	"require_admin_approval":        boolSetting("require_admin_approval"),
	"require_email_verification":    validateRequireEmailVerification,
	"restrict_users_to_single_site": boolSetting("restrict_users_to_single_site"),
	"session_lifetime_days":         intInRange("session_lifetime_days", services.MinSessionLifetimeDays, services.MaxSessionLifetimeDays),
	"site_name":                     validateSiteName,
	"two_factor_requirement":        validateTwoFactorRequirement,
}

// settingDefaults are reported for keys that have never been saved, so the
// admin UI shows the value the server actually applies.
var settingDefaults = map[string]interface{}{
	"agent_access_enabled":        false,
	"allowed_origins":             []string{},
	"api_usage_retention_days":    services.DefaultAPIUsageRetentionDays,
	"audit_log_retention_days":    365,
	"email_outbox_retention_days": services.DefaultEmailOutboxRetentionDays,
	"require_email_verification":  services.DefaultRequireEmailVerification,
	"session_lifetime_days":       services.DefaultSessionLifetimeDays,
	"two_factor_requirement":      string(services.TwoFactorRequirementOff),
}

const (
	minUploadSizeMB      = 1
	maxUploadSizeMB      = 10240
	maxSiteNameLength    = 80
	maxAllowedOrigins    = 50
	maxAllowedOriginSize = 255
)

// assignableDefaultRoles are the only roles permitted as the registration
// default. Elevated roles (admin/super_admin) must never be self-assignable to
// users created via public registration.
var assignableDefaultRoles = map[string]bool{
	string(models.RoleEditor): true,
	string(models.RoleAuthor): true,
	string(models.RoleViewer): true,
}

func normalizeSettingsPayload(values map[string]interface{}) (map[string]interface{}, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("no settings provided")
	}
	normalized := make(map[string]interface{}, len(values))
	for key, value := range values {
		rule, ok := settingRules[key]
		if !ok {
			return nil, fmt.Errorf("unknown setting key: %s", key)
		}
		next, err := rule(value)
		if err != nil {
			return nil, err
		}
		normalized[key] = next
	}
	return normalized, nil
}

func boolSetting(key string) settingRule {
	return func(value interface{}) (interface{}, error) {
		typed, ok := value.(bool)
		if !ok {
			return nil, fmt.Errorf("%s must be true or false", key)
		}
		return typed, nil
	}
}

func intInRange(key string, minValue, maxValue int) settingRule {
	return func(value interface{}) (interface{}, error) {
		parsed, err := settingInt(value)
		if err != nil || parsed < minValue || parsed > maxValue {
			return nil, fmt.Errorf("%s must be a whole number between %d and %d", key, minValue, maxValue)
		}
		return parsed, nil
	}
}

func validateSiteName(value interface{}) (interface{}, error) {
	name, ok := value.(string)
	name = strings.TrimSpace(name)
	if !ok || name == "" || utf8.RuneCountInString(name) > maxSiteNameLength {
		return nil, fmt.Errorf("site_name must be between 1 and %d characters", maxSiteNameLength)
	}
	return name, nil
}

func validateDefaultUserRole(value interface{}) (interface{}, error) {
	role, ok := value.(string)
	if !ok || !assignableDefaultRoles[role] {
		return nil, fmt.Errorf("default_user_role must be one of: editor, author, viewer")
	}
	return role, nil
}

func validateAuditLogRetention(value interface{}) (interface{}, error) {
	days, err := settingInt(value)
	if err != nil {
		return nil, fmt.Errorf("audit_log_retention_days must be an integer")
	}
	if days != 0 && (days < 30 || days > 3650) {
		return nil, fmt.Errorf("audit_log_retention_days must be 0 (forever) or between 30 and 3650")
	}
	return days, nil
}

func validateTwoFactorRequirement(value interface{}) (interface{}, error) {
	requirement, ok := value.(string)
	if !ok || !services.ValidTwoFactorRequirement(requirement) {
		return nil, fmt.Errorf("two_factor_requirement must be one of: off, admins, everyone")
	}
	return requirement, nil
}

func validateRequireEmailVerification(value interface{}) (interface{}, error) {
	required, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("require_email_verification must be true or false")
	}
	if required {
		manager := plugins.Get()
		if manager == nil || !manager.IsEmailConfigured() {
			return nil, fmt.Errorf("email verification requires the global email plugin to be enabled and configured")
		}
	}
	return required, nil
}

// normalizeAllowedOrigins accepts a list of browser origins (scheme, host and
// optional port) and stores them lowercased without a trailing slash, the form
// browsers send in the Origin header. Wildcards are rejected because the CORS
// middleware allows credentials.
func normalizeAllowedOrigins(value interface{}) (interface{}, error) {
	raw, ok := value.([]interface{})
	if !ok {
		return nil, fmt.Errorf("allowed_origins must be a list of origins")
	}
	if len(raw) > maxAllowedOrigins {
		return nil, fmt.Errorf("allowed_origins can list at most %d origins", maxAllowedOrigins)
	}
	seen := make(map[string]bool, len(raw))
	origins := make([]interface{}, 0, len(raw))
	for _, item := range raw {
		text, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("allowed_origins must be a list of origins")
		}
		origin, err := normalizeOrigin(text)
		if err != nil {
			return nil, err
		}
		if seen[origin] {
			continue
		}
		seen[origin] = true
		origins = append(origins, origin)
	}
	return origins, nil
}

func normalizeOrigin(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	invalid := fmt.Errorf("%q is not a valid origin; use a form like https://example.com", trimmed)
	if trimmed == "" || len(trimmed) > maxAllowedOriginSize || strings.Contains(trimmed, "*") {
		return "", invalid
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", invalid
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") ||
		parsed.Host == "" || parsed.Hostname() == "" ||
		parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", invalid
	}
	// Browsers omit the scheme's default port from the Origin header.
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := parsed.Port()
	if port != "" && !(scheme == "https" && port == "443") && !(scheme == "http" && port == "80") {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

func settingInt(value interface{}) (int, error) {
	switch typed := value.(type) {
	case float64:
		if math.Trunc(typed) != typed {
			return 0, fmt.Errorf("not an integer")
		}
		return int(typed), nil
	case int:
		return typed, nil
	case int64:
		return int(typed), nil
	case json.Number:
		parsed, err := typed.Int64()
		return int(parsed), err
	default:
		return 0, fmt.Errorf("not an integer")
	}
}
