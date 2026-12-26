package services

import (
	"errors"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"

	"gorm.io/gorm"
)

type SettingsService struct {
	db             *gorm.DB
	cache          map[string]interface{}
	mu             sync.RWMutex
	refreshMu      sync.Mutex
	cacheExpiresAt time.Time
}

const (
	settingsCacheTTL        = 5 * time.Second
	settingsCacheRetryDelay = time.Second
)

var (
	settingsInstance *SettingsService
	settingsOnce     sync.Once
	settingsClockMu  sync.RWMutex
	settingsCacheNow = time.Now
)

func NewSettingsService(db *gorm.DB) *SettingsService {
	if db == nil {
		db = database.GetDB()
	}
	return &SettingsService{
		db:    db,
		cache: make(map[string]interface{}),
	}
}

func GetSettings() *SettingsService {
	settingsOnce.Do(func() {
		settingsInstance = NewSettingsService(database.GetDB())
		_ = settingsInstance.LoadAll()
	})
	return settingsInstance
}

func ResetSettingsForTests() {
	settingsInstance = nil
	settingsOnce = sync.Once{}
}

func (s *SettingsService) LoadAll() error {
	if s == nil || s.db == nil {
		return errors.New("settings database is unavailable")
	}
	var settings []models.Setting
	if err := s.db.Find(&settings).Error; err != nil {
		return err
	}

	next := make(map[string]interface{}, len(settings))
	for _, setting := range settings {
		next[setting.Key] = setting.Value.Data
	}

	s.mu.Lock()
	s.cache = next
	s.cacheExpiresAt = settingsNow().Add(settingsCacheTTL)
	s.mu.Unlock()
	return nil
}

func (s *SettingsService) Reload() error {
	return s.LoadAll()
}

func (s *SettingsService) Get(key string, defaultValue interface{}) interface{} {
	s.refreshIfExpired()

	s.mu.RLock()
	defer s.mu.RUnlock()

	if val, ok := s.cache[key]; ok {
		return val
	}
	return defaultValue
}

// refreshIfExpired bounds cross-process settings staleness while coalescing
// reloads within this process. A transient database failure preserves the last
// known values and retries shortly instead of creating a query storm.
func (s *SettingsService) refreshIfExpired() {
	now := settingsNow()
	s.mu.RLock()
	fresh := now.Before(s.cacheExpiresAt)
	s.mu.RUnlock()
	if fresh {
		return
	}

	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	now = settingsNow()
	s.mu.RLock()
	fresh = now.Before(s.cacheExpiresAt)
	s.mu.RUnlock()
	if fresh {
		return
	}
	if err := s.LoadAll(); err != nil {
		s.mu.Lock()
		s.cacheExpiresAt = now.Add(settingsCacheRetryDelay)
		s.mu.Unlock()
	}
}

func settingsNow() time.Time {
	settingsClockMu.RLock()
	clock := settingsCacheNow
	settingsClockMu.RUnlock()
	return clock()
}

// SetSettingsCacheClockForTests controls cache expiry without sleeps. The
// returned function restores the production clock.
func SetSettingsCacheClockForTests(clock func() time.Time) func() {
	settingsClockMu.Lock()
	previous := settingsCacheNow
	if clock != nil {
		settingsCacheNow = clock
	}
	settingsClockMu.Unlock()
	return func() {
		settingsClockMu.Lock()
		settingsCacheNow = previous
		settingsClockMu.Unlock()
	}
}

func (s *SettingsService) GetString(key string, defaultValue string) string {
	if val := s.Get(key, nil); val != nil {
		if str, ok := val.(string); ok {
			return str
		}
	}
	return defaultValue
}

func (s *SettingsService) GetBool(key string, defaultValue bool) bool {
	if val := s.Get(key, nil); val != nil {
		if b, ok := val.(bool); ok {
			return b
		}
	}
	return defaultValue
}

func (s *SettingsService) GetInt(key string, defaultValue int) int {
	if val := s.Get(key, nil); val != nil {
		if f, ok := val.(float64); ok {
			return int(f)
		}
		if i, ok := val.(int); ok {
			return i
		}
	}
	return defaultValue
}

func (s *SettingsService) GetStringSlice(key string, defaultValue []string) []string {
	if val := s.Get(key, nil); val != nil {
		if slice, ok := val.([]string); ok {
			return append([]string(nil), slice...)
		}
		if slice, ok := val.([]interface{}); ok {
			result := make([]string, 0, len(slice))
			for _, v := range slice {
				if str, ok := v.(string); ok {
					result = append(result, str)
				}
			}
			return result
		}
	}
	return defaultValue
}

func (s *SettingsService) Set(key string, value interface{}, userID string) error {
	return s.SetMany(map[string]interface{}{key: value}, userID)
}

// SetMany persists related settings atomically and updates the in-memory cache
// only after the database transaction commits.
func (s *SettingsService) SetMany(values map[string]interface{}, userID string) error {
	if s == nil || s.db == nil {
		return errors.New("settings database is unavailable")
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := assertSettingsKeepUsableSuperAdmin(tx, values); err != nil {
			return err
		}
		for key, value := range values {
			setting := models.Setting{
				Key:   key,
				Value: models.JSONValue{Data: value},
			}
			if userID != "" {
				uid := userID
				setting.UpdatedBy = &uid
			}
			if err := tx.Save(&setting).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}

	s.mu.Lock()
	for key, value := range values {
		s.cache[key] = value
	}
	s.cacheExpiresAt = settingsNow().Add(settingsCacheTTL)
	s.mu.Unlock()
	return nil
}

func (s *SettingsService) IsRegistrationEnabled() bool {
	return s.GetBool("registration_enabled", true)
}

func (s *SettingsService) RequireEmailVerification() bool {
	return s.GetBool(settingRequireEmailVerification, DefaultRequireEmailVerification)
}

func (s *SettingsService) RequireAdminApproval() bool {
	return s.GetBool(settingRequireAdminApproval, true)
}

const settingRestrictUsersToSingleSite = "restrict_users_to_single_site"

func (s *SettingsService) RestrictUsersToSingleSite() bool {
	return s.GetBool(settingRestrictUsersToSingleSite, false)
}

// SettingAgentAccessEnabled turns the MCP server and its OAuth endpoints on
// for the instance. It is off until an administrator enables it.
const SettingAgentAccessEnabled = "agent_access_enabled"

// AgentAccessEnabled reports whether AI apps may connect through MCP.
func (s *SettingsService) AgentAccessEnabled() bool {
	return s.GetBool(SettingAgentAccessEnabled, false)
}

// readSetting reads one setting through db instead of the process cache.
// Callers inside a transaction use it so they see the committed value and
// reuse the transaction's connection rather than waiting for a cache refresh
// on a second one.
func readSetting[T any](db *gorm.DB, key string, defaultValue T) (T, error) {
	var settings []models.Setting
	if err := db.Select("value").Where("key = ?", key).Limit(1).Find(&settings).Error; err != nil {
		return defaultValue, err
	}
	if len(settings) == 0 {
		return defaultValue, nil
	}
	if value, ok := settings[0].Value.Data.(T); ok {
		return value, nil
	}
	return defaultValue, nil
}

func (s *SettingsService) GetDefaultUserRole() string {
	role := s.GetString("default_user_role", string(models.RoleAuthor))
	// Defense in depth: never hand out an elevated role as the registration
	// default, even if the stored value was tampered with directly in the DB.
	switch models.UserRole(role) {
	case models.RoleEditor, models.RoleAuthor, models.RoleViewer:
		return role
	default:
		return string(models.RoleAuthor)
	}
}

const (
	settingSiteName = "site_name"
	defaultSiteName = "WalnutCMS"
)

func (s *SettingsService) GetSiteName() string {
	return s.GetString(settingSiteName, defaultSiteName)
}

const defaultMaxUploadSizeMB = 50

func (s *SettingsService) GetMaxUploadSizeMB() int {
	return s.GetInt("max_upload_size_mb", defaultMaxUploadSizeMB)
}

// GetMaxUploadSizeBytes returns the enforced upload limit. Non-positive
// settings fall back to the default rather than disabling uploads.
func (s *SettingsService) GetMaxUploadSizeBytes() int64 {
	maxUploadSizeMB := s.GetMaxUploadSizeMB()
	if maxUploadSizeMB <= 0 {
		maxUploadSizeMB = defaultMaxUploadSizeMB
	}
	return int64(maxUploadSizeMB) << 20
}

// GetAuditLogRetentionDays returns how long audit logs are kept.
// 0 means forever; otherwise values are expected in [30, 3650].
func (s *SettingsService) GetAuditLogRetentionDays() int {
	days := s.GetInt("audit_log_retention_days", 365)
	if days < 0 {
		return 365
	}
	return days
}

func (s *SettingsService) GetAllowedOrigins() []string {
	return s.GetStringSlice("allowed_origins", []string{})
}

// Limits for admin-configurable policies. The settings handler validates
// writes against these, and the getters below fall back to the default when a
// stored value is out of range, so a bad row can never weaken the policy.
const (
	DefaultSessionLifetimeDays = 30
	MinSessionLifetimeDays     = 1
	MaxSessionLifetimeDays     = 90

	DefaultAPIUsageRetentionDays = 90
	// The analytics screen offers a 90-day range, so usage history is never
	// pruned below it.
	MinAPIUsageRetentionDays = 90
	MaxAPIUsageRetentionDays = 730

	DefaultEmailOutboxRetentionDays = 7
	MinEmailOutboxRetentionDays     = 1
	MaxEmailOutboxRetentionDays     = 90
)

func (s *SettingsService) boundedInt(key string, defaultValue, minValue, maxValue int) int {
	value := s.GetInt(key, defaultValue)
	if value < minValue || value > maxValue {
		return defaultValue
	}
	return value
}

// GetSessionLifetime is how long a new sign-in session lasts. Existing
// sessions keep the expiry they were issued with.
func (s *SettingsService) GetSessionLifetime() time.Duration {
	days := s.boundedInt("session_lifetime_days", DefaultSessionLifetimeDays, MinSessionLifetimeDays, MaxSessionLifetimeDays)
	return time.Duration(days) * 24 * time.Hour
}

func (s *SettingsService) GetAPIUsageRetention() time.Duration {
	days := s.boundedInt("api_usage_retention_days", DefaultAPIUsageRetentionDays, MinAPIUsageRetentionDays, MaxAPIUsageRetentionDays)
	return time.Duration(days) * 24 * time.Hour
}

func (s *SettingsService) GetEmailOutboxRetention() time.Duration {
	days := s.boundedInt("email_outbox_retention_days", DefaultEmailOutboxRetentionDays, MinEmailOutboxRetentionDays, MaxEmailOutboxRetentionDays)
	return time.Duration(days) * 24 * time.Hour
}

// TwoFactorRequirement says which accounts must enroll an authenticator
// before they can use the admin API.
type TwoFactorRequirement string

const (
	TwoFactorRequirementOff      TwoFactorRequirement = "off"
	TwoFactorRequirementAdmins   TwoFactorRequirement = "admins"
	TwoFactorRequirementEveryone TwoFactorRequirement = "everyone"
)

func ValidTwoFactorRequirement(value string) bool {
	switch TwoFactorRequirement(value) {
	case TwoFactorRequirementOff, TwoFactorRequirementAdmins, TwoFactorRequirementEveryone:
		return true
	default:
		return false
	}
}

func (s *SettingsService) GetTwoFactorRequirement() TwoFactorRequirement {
	value := s.GetString("two_factor_requirement", string(TwoFactorRequirementOff))
	if !ValidTwoFactorRequirement(value) {
		return TwoFactorRequirementOff
	}
	return TwoFactorRequirement(value)
}

// TwoFactorRequiredForRole reports whether an account with this global role
// must have two-factor authentication enabled.
func (s *SettingsService) TwoFactorRequiredForRole(role string) bool {
	switch s.GetTwoFactorRequirement() {
	case TwoFactorRequirementEveryone:
		return true
	case TwoFactorRequirementAdmins:
		return role == string(models.RoleSuperAdmin) || role == string(models.RoleAdmin)
	default:
		return false
	}
}
