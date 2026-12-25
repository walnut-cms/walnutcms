package services

import (
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type APIBehavior struct {
	DefaultMode string `json:"default_mode"`
}

type SiteAPIBehavior struct {
	SiteID            string  `json:"site_id"`
	APIModeOverride   *string `json:"api_mode_override,omitempty"`
	EffectiveAPIMode  string  `json:"effective_api_mode"`
	PublicRESTBaseURL string  `json:"public_rest_base_url"`
	PublicGraphQLURL  string  `json:"public_graphql_url"`
	PublicAPIBaseURL  string  `json:"public_api_base_url"`
}

var validAPIModes = map[string]struct{}{
	models.APIModeREST:     {},
	models.APIModeGraphQL:  {},
	models.APIModeBoth:     {},
	models.APIModeDisabled: {},
}

func NormalizeAPIMode(mode string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	if normalized == "" {
		normalized = models.APIModeREST
	}
	if _, ok := validAPIModes[normalized]; !ok {
		return "", apperror.Invalid("api mode must be rest, graphql, both, or disabled")
	}
	return normalized, nil
}

func GetDefaultAPIMode() string {
	mode := GetSettings().GetString("api_default_mode", models.APIModeREST)
	normalized, err := NormalizeAPIMode(mode)
	if err != nil {
		return models.APIModeREST
	}
	return normalized
}

func SetDefaultAPIMode(mode string, userID string) error {
	normalized, err := NormalizeAPIMode(mode)
	if err != nil {
		return err
	}
	return GetSettings().Set("api_default_mode", normalized, userID)
}

func ResolveSiteAPIMode(siteID string) (string, error) {
	var site models.Site
	if err := database.GetDB().Select("id", "api_mode_override").First(&site, "id = ?", siteID).Error; err != nil {
		return "", err
	}
	return EffectiveAPIMode(&site), nil
}

// EffectiveAPIMode resolves the public API protocol mode from an already-loaded site.
func EffectiveAPIMode(site *models.Site) string {
	if site != nil && site.APIModeOverride != nil && strings.TrimSpace(*site.APIModeOverride) != "" {
		if mode, err := NormalizeAPIMode(*site.APIModeOverride); err == nil {
			return mode
		}
	}
	return GetDefaultAPIMode()
}

func ProtocolAllowed(mode string, protocol string) bool {
	switch mode {
	case models.APIModeBoth:
		return protocol == models.APIModeREST || protocol == models.APIModeGraphQL
	case models.APIModeREST:
		return protocol == models.APIModeREST
	case models.APIModeGraphQL:
		return protocol == models.APIModeGraphQL
	default:
		return false
	}
}

func SetSiteAPIModeOverride(siteID string, modeOverride *string) (*models.Site, error) {
	var site models.Site
	if err := database.GetDB().First(&site, "id = ?", siteID).Error; err != nil {
		return nil, err
	}

	if modeOverride == nil || strings.TrimSpace(*modeOverride) == "" {
		site.APIModeOverride = nil
	} else {
		normalized, err := NormalizeAPIMode(*modeOverride)
		if err != nil {
			return nil, err
		}
		site.APIModeOverride = &normalized
	}

	if err := database.GetDB().Save(&site).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

type APICachePolicyInput struct {
	SiteID                      *string `json:"site_id,omitempty"`
	Name                        string  `json:"name"`
	Method                      string  `json:"method"`
	PathPattern                 string  `json:"path_pattern"`
	GraphQLOperationName        *string `json:"graphql_operation_name,omitempty"`
	CacheEnabled                bool    `json:"cache_enabled"`
	BrowserMaxAgeSeconds        int     `json:"browser_max_age_seconds"`
	SharedMaxAgeSeconds         int     `json:"shared_max_age_seconds"`
	StaleWhileRevalidateSeconds int     `json:"stale_while_revalidate_seconds"`
	ServerTTLSeconds            int     `json:"server_ttl_seconds"`
	Priority                    int     `json:"priority"`
}

type CachePolicyLookup struct {
	SiteID               string
	Method               string
	Path                 string
	GraphQLOperationName string
}

func DefaultCachePolicy() *models.APICachePolicy {
	return &models.APICachePolicy{
		Name:                        "Default",
		Method:                      "*",
		PathPattern:                 "*",
		CacheEnabled:                true,
		BrowserMaxAgeSeconds:        60,
		SharedMaxAgeSeconds:         3600,
		StaleWhileRevalidateSeconds: 600,
		ServerTTLSeconds:            3600,
	}
}

func ListAPICachePolicies(siteID *string) ([]models.APICachePolicy, error) {
	var policies []models.APICachePolicy
	query := database.GetDB().Order("site_id NULLS FIRST, priority DESC, created_at ASC")
	if siteID != nil {
		query = query.Where("site_id = ?", *siteID)
	}
	if err := query.Find(&policies).Error; err != nil {
		return nil, err
	}
	return policies, nil
}

func CreateAPICachePolicy(input APICachePolicyInput, userID string) (*models.APICachePolicy, error) {
	policy, err := policyFromInput(input, userID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	policy.ID = uuid.NewString()
	policy.CreatedAt = now
	policy.UpdatedAt = now

	values := map[string]interface{}{
		"id":                             policy.ID,
		"site_id":                        policy.SiteID,
		"name":                           policy.Name,
		"method":                         policy.Method,
		"path_pattern":                   policy.PathPattern,
		"graphql_operation_name":         policy.GraphQLOperationName,
		"cache_enabled":                  policy.CacheEnabled,
		"browser_max_age_seconds":        policy.BrowserMaxAgeSeconds,
		"shared_max_age_seconds":         policy.SharedMaxAgeSeconds,
		"stale_while_revalidate_seconds": policy.StaleWhileRevalidateSeconds,
		"server_ttl_seconds":             policy.ServerTTLSeconds,
		"priority":                       policy.Priority,
		"updated_by":                     policy.UpdatedBy,
		"created_at":                     policy.CreatedAt,
		"updated_at":                     policy.UpdatedAt,
	}

	if err := database.GetDB().Table("api_cache_policies").Create(values).Error; err != nil {
		return nil, err
	}
	return policy, nil
}

func UpdateAPICachePolicy(id string, input APICachePolicyInput, userID string) (*models.APICachePolicy, error) {
	var policy models.APICachePolicy
	if err := database.GetDB().First(&policy, "id = ?", id).Error; err != nil {
		return nil, err
	}

	updated, err := policyFromInput(input, userID)
	if err != nil {
		return nil, err
	}

	policy.SiteID = updated.SiteID
	policy.Name = updated.Name
	policy.Method = updated.Method
	policy.PathPattern = updated.PathPattern
	policy.GraphQLOperationName = updated.GraphQLOperationName
	policy.CacheEnabled = updated.CacheEnabled
	policy.BrowserMaxAgeSeconds = updated.BrowserMaxAgeSeconds
	policy.SharedMaxAgeSeconds = updated.SharedMaxAgeSeconds
	policy.StaleWhileRevalidateSeconds = updated.StaleWhileRevalidateSeconds
	policy.ServerTTLSeconds = updated.ServerTTLSeconds
	policy.Priority = updated.Priority
	policy.UpdatedBy = updated.UpdatedBy
	policy.UpdatedAt = time.Now()

	if err := database.GetDB().Save(&policy).Error; err != nil {
		return nil, err
	}
	return &policy, nil
}

func GetAPICachePolicy(id string) (*models.APICachePolicy, error) {
	var policy models.APICachePolicy
	if err := database.GetDB().First(&policy, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &policy, nil
}

func DeleteAPICachePolicy(id string) error {
	result := database.GetDB().Delete(&models.APICachePolicy{}, "id = ?", id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func policyFromInput(input APICachePolicyInput, userID string) (*models.APICachePolicy, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, apperror.Invalid("name is required")
	}

	method := strings.ToUpper(strings.TrimSpace(input.Method))
	if method == "" {
		method = "GET"
	}
	if method != "GET" && method != "POST" && method != "*" {
		return nil, apperror.Invalid("method must be GET, POST, or *")
	}

	pathPattern := strings.TrimSpace(input.PathPattern)
	if pathPattern == "" {
		pathPattern = "*"
	}

	normalizeSeconds := func(value int) int {
		if value < 0 {
			return 0
		}
		return value
	}

	var operation *string
	if input.GraphQLOperationName != nil && strings.TrimSpace(*input.GraphQLOperationName) != "" {
		normalized := strings.TrimSpace(*input.GraphQLOperationName)
		operation = &normalized
	}

	var updatedBy *string
	if userID != "" {
		updatedBy = &userID
	}

	return &models.APICachePolicy{
		SiteID:                      input.SiteID,
		Name:                        name,
		Method:                      method,
		PathPattern:                 pathPattern,
		GraphQLOperationName:        operation,
		CacheEnabled:                input.CacheEnabled,
		BrowserMaxAgeSeconds:        normalizeSeconds(input.BrowserMaxAgeSeconds),
		SharedMaxAgeSeconds:         normalizeSeconds(input.SharedMaxAgeSeconds),
		StaleWhileRevalidateSeconds: normalizeSeconds(input.StaleWhileRevalidateSeconds),
		ServerTTLSeconds:            normalizeSeconds(input.ServerTTLSeconds),
		Priority:                    input.Priority,
		UpdatedBy:                   updatedBy,
	}, nil
}

func cachePolicyRankMatched(policy *models.APICachePolicy, lookup CachePolicyLookup) int {
	if policy.Method != "*" && !strings.EqualFold(policy.Method, lookup.Method) {
		return -1
	}
	if policy.SiteID != nil && *policy.SiteID != lookup.SiteID {
		return -1
	}
	if policy.GraphQLOperationName != nil {
		if lookup.GraphQLOperationName == "" || *policy.GraphQLOperationName != lookup.GraphQLOperationName {
			return -1
		}
	}

	isSite := policy.SiteID != nil
	hasOperation := policy.GraphQLOperationName != nil
	isDefaultPath := strings.TrimSpace(policy.PathPattern) == "*"

	switch {
	case isSite && hasOperation:
		return 6
	case isSite && !isDefaultPath:
		return 5
	case isSite:
		return 4
	case hasOperation:
		return 3
	case !isDefaultPath:
		return 2
	default:
		return 1
	}
}

func compileCachePath(pattern string) (*regexp.Regexp, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		pattern = "*"
	}
	expression := regexp.QuoteMeta(pattern)
	for _, placeholder := range []string{"site", "typeKey", "slug"} {
		expression = strings.ReplaceAll(expression, `\{`+placeholder+`\}`, `[^/]+`)
	}
	expression = strings.ReplaceAll(expression, `\*`, `.*`)
	return regexp.Compile("^" + expression + "$")
}
