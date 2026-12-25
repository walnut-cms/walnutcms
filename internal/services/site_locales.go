package services

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	cache "github.com/patrickmn/go-cache"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	ErrCodeUnknownLocale = "unknown_locale"
	ErrCodeLocaleInUse   = "locale_in_use"
)

// localeFilterAll is the admin list filter that keeps every locale.
const localeFilterAll = "all"

// SiteLocaleSet is a site's locale configuration, resolved once per request
// from the locale cache.
type SiteLocaleSet struct {
	SiteID  string
	Default string
	Locales []models.SiteLocale
	byCode  map[string]models.SiteLocale
}

func newSiteLocaleSet(siteID string, locales []models.SiteLocale) *SiteLocaleSet {
	set := &SiteLocaleSet{SiteID: siteID, Locales: locales, byCode: make(map[string]models.SiteLocale, len(locales))}
	for _, locale := range locales {
		set.byCode[locale.Code] = locale
		if locale.IsDefault {
			set.Default = locale.Code
		}
	}
	return set
}

func (s *SiteLocaleSet) Has(code string) bool {
	_, ok := s.byCode[code]
	return ok
}

// Resolve returns the locale to read: requested when given, else the site
// default. An unknown locale is a client error.
func (s *SiteLocaleSet) Resolve(requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		if s.Default == "" {
			return "", errors.New("site has no default locale")
		}
		return s.Default, nil
	}
	if !s.Has(requested) {
		return "", apperror.WithCode(apperror.KindInvalid, ErrCodeUnknownLocale, fmt.Sprintf("unknown locale %q", requested))
	}
	return requested, nil
}

// Chain returns the locales to try for a read of requested: the locale, then
// its fallback, then that locale's fallback, and the site default last. With
// fallback off the chain is the requested locale alone.
func (s *SiteLocaleSet) Chain(requested string, fallback bool) ([]string, error) {
	locale, err := s.Resolve(requested)
	if err != nil {
		return nil, err
	}
	chain := []string{locale}
	if !fallback {
		return chain, nil
	}
	current := s.byCode[locale]
	for current.FallbackCode != nil {
		next := *current.FallbackCode
		if slices.Contains(chain, next) {
			break
		}
		chain = append(chain, next)
		current = s.byCode[next]
	}
	if s.Default != "" && !slices.Contains(chain, s.Default) {
		chain = append(chain, s.Default)
	}
	return chain, nil
}

var siteLocaleCache = struct {
	sync.RWMutex
	enabled bool
	store   *cache.Cache
}{store: cache.New(time.Minute, 5*time.Minute)}

// SetSiteLocaleCacheEnabled turns the process-local locale cache on. It
// follows the public response cache setting: deployments with several API
// processes leave both off so every request reads committed state.
func SetSiteLocaleCacheEnabled(enabled bool) {
	siteLocaleCache.Lock()
	siteLocaleCache.enabled = enabled
	siteLocaleCache.Unlock()
	if !enabled {
		siteLocaleCache.store.Flush()
	}
}

// ResetSiteLocaleCacheForTests drops every cached locale set, for tests that
// recreate sites between cases.
func ResetSiteLocaleCacheForTests() {
	siteLocaleCache.store.Flush()
}

func InvalidateSiteLocaleCache(siteID string) {
	siteLocaleCache.store.Delete(siteID)
}

// LoadSiteLocaleSet returns the site's locales, from the cache when it is on.
func LoadSiteLocaleSet(db *gorm.DB, siteID string) (*SiteLocaleSet, error) {
	siteLocaleCache.RLock()
	enabled := siteLocaleCache.enabled
	siteLocaleCache.RUnlock()
	if enabled {
		if value, found := siteLocaleCache.store.Get(siteID); found {
			return value.(*SiteLocaleSet), nil
		}
	}
	locales, err := listSiteLocales(db, siteID)
	if err != nil {
		return nil, err
	}
	set := newSiteLocaleSet(siteID, locales)
	if enabled {
		siteLocaleCache.store.SetDefault(siteID, set)
	}
	return set, nil
}

func listSiteLocales(db *gorm.DB, siteID string) ([]models.SiteLocale, error) {
	var locales []models.SiteLocale
	err := db.Where("site_id = ?", siteID).Order("position ASC, code ASC").Find(&locales).Error
	return locales, err
}

// DashboardLocales are the languages the admin dashboard ships strings for.
// A user's ui_locale must be one of them.
var DashboardLocales = []string{models.DefaultLocaleCode}

type LocaleService struct {
	db *gorm.DB
}

func NewLocaleService(db *gorm.DB) *LocaleService {
	return &LocaleService{db: db}
}

type SiteLocaleInput struct {
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	FallbackCode *string `json:"fallback_code"`
}

// SiteLocalePatch changes some of a locale's settings. FallbackSet
// distinguishes "clear the fallback" from "leave it unchanged".
type SiteLocalePatch struct {
	Name         *string
	FallbackCode *string
	FallbackSet  bool
	Position     *int
}

type LocaleUsage struct {
	ContentEntries    int64 `json:"content_entries"`
	TermTranslations  int64 `json:"term_translations"`
	AssetTranslations int64 `json:"asset_translations"`
	FormTranslations  int64 `json:"form_translations"`
	FallbackFor       int64 `json:"fallback_for"`
}

// LocaleInUseError blocks deleting a locale that content entries or other
// locales still use.
type LocaleInUseError struct {
	Usage LocaleUsage
}

func (e *LocaleInUseError) Error() string {
	return "locale is still in use"
}

// validLocaleCode reports whether a site may use code. "all" has the shape of
// a language code, but admin lists use it to mean every locale.
func validLocaleCode(code string) bool {
	return code != localeFilterAll && models.LocaleCodePattern.MatchString(code)
}

func (s *LocaleService) List(siteID string) ([]models.SiteLocale, error) {
	return listSiteLocales(s.db, siteID)
}

// EnsureDefaultLocale gives a site its first locale when it has none. Site
// creation and bootstrap call it inside their transaction.
func EnsureDefaultLocale(tx *gorm.DB, siteID string, code string, name string) error {
	code = strings.TrimSpace(code)
	if code == "" {
		code = models.DefaultLocaleCode
	}
	if !validLocaleCode(code) {
		return apperror.Invalidf("invalid locale code %q", code)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = code
		if code == models.DefaultLocaleCode {
			name = models.DefaultLocaleName
		}
	}
	var count int64
	if err := tx.Model(&models.SiteLocale{}).Where("site_id = ?", siteID).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	now := time.Now()
	return tx.Create(&models.SiteLocale{SiteID: siteID, Code: code, Name: name, IsDefault: true, CreatedAt: now, UpdatedAt: now}).Error
}

func (s *LocaleService) Create(siteID string, input SiteLocaleInput) (*models.SiteLocale, error) {
	code := strings.TrimSpace(input.Code)
	if !validLocaleCode(code) {
		return nil, apperror.Invalidf("invalid locale code %q: use a BCP 47 code such as en, fr or fr-CA", code)
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = code
	}
	var created models.SiteLocale
	err := s.db.Transaction(func(tx *gorm.DB) error {
		locales, err := lockSiteLocales(tx, siteID)
		if err != nil {
			return err
		}
		for _, locale := range locales {
			if locale.Code == code {
				return apperror.Conflictf("locale %s already exists", code)
			}
		}
		fallback, err := normalizeFallback(input.FallbackCode, code, locales)
		if err != nil {
			return err
		}
		position := 0
		for _, locale := range locales {
			position = max(position, locale.Position+1)
		}
		now := time.Now()
		created = models.SiteLocale{
			SiteID: siteID, Code: code, Name: name, FallbackCode: fallback,
			IsDefault: len(locales) == 0, Position: position, CreatedAt: now, UpdatedAt: now,
		}
		return tx.Create(&created).Error
	})
	if err != nil {
		return nil, err
	}
	s.afterChange(siteID)
	return &created, nil
}

func (s *LocaleService) Update(siteID string, code string, patch SiteLocalePatch) (*models.SiteLocale, error) {
	var updated models.SiteLocale
	err := s.db.Transaction(func(tx *gorm.DB) error {
		locales, err := lockSiteLocales(tx, siteID)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(locales, func(locale models.SiteLocale) bool { return locale.Code == code })
		if index < 0 {
			return gorm.ErrRecordNotFound
		}
		locale := locales[index]
		if patch.Name != nil {
			name := strings.TrimSpace(*patch.Name)
			if name == "" {
				return apperror.Invalid("name is required")
			}
			locale.Name = name
		}
		if patch.FallbackSet {
			fallback, err := normalizeFallback(patch.FallbackCode, code, locales)
			if err != nil {
				return err
			}
			if locale.IsDefault && fallback != nil {
				return apperror.Invalid("the default locale cannot fall back to another locale")
			}
			locale.FallbackCode = fallback
			locales[index] = locale
			if err := assertNoFallbackCycle(locales); err != nil {
				return err
			}
		}
		if patch.Position != nil {
			if *patch.Position < 0 {
				return apperror.Invalid("position must be zero or more")
			}
			locale.Position = *patch.Position
		}
		locale.UpdatedAt = time.Now()
		if err := tx.Model(&models.SiteLocale{}).Where("site_id = ? AND code = ?", siteID, code).
			Updates(map[string]any{"name": locale.Name, "fallback_code": locale.FallbackCode, "position": locale.Position, "updated_at": locale.UpdatedAt}).Error; err != nil {
			return err
		}
		updated = locale
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.afterChange(siteID)
	return &updated, nil
}

// MakeDefault moves the default flag. No content moves: entries keep their
// locale, and base values on terms, assets and forms are not tied to one.
func (s *LocaleService) MakeDefault(siteID string, code string) error {
	err := s.db.Transaction(func(tx *gorm.DB) error {
		locales, err := lockSiteLocales(tx, siteID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(locales, func(locale models.SiteLocale) bool { return locale.Code == code }) {
			return gorm.ErrRecordNotFound
		}
		now := time.Now()
		if err := tx.Model(&models.SiteLocale{}).Where("site_id = ? AND is_default", siteID).
			Updates(map[string]any{"is_default": false, "updated_at": now}).Error; err != nil {
			return err
		}
		// The default ends every fallback chain, so it has no fallback itself.
		return tx.Model(&models.SiteLocale{}).Where("site_id = ? AND code = ?", siteID, code).
			Updates(map[string]any{"is_default": true, "fallback_code": nil, "updated_at": now}).Error
	})
	if err != nil {
		return err
	}
	s.afterChange(siteID)
	return nil
}

func (s *LocaleService) Usage(siteID string, code string) (LocaleUsage, error) {
	var locale models.SiteLocale
	if err := s.db.Select("code").First(&locale, "site_id = ? AND code = ?", siteID, code).Error; err != nil {
		return LocaleUsage{}, err
	}
	return localeUsage(s.db, siteID, code)
}

func localeUsage(db *gorm.DB, siteID string, code string) (LocaleUsage, error) {
	var usage LocaleUsage
	counts := []struct {
		dest  *int64
		model any
		where string
	}{
		{&usage.ContentEntries, &models.ContentEntry{}, "site_id = ? AND locale_code = ?"},
		{&usage.TermTranslations, &models.TaxonomyTermTranslation{}, "site_id = ? AND locale_code = ?"},
		{&usage.AssetTranslations, &models.AssetTranslation{}, "site_id = ? AND locale_code = ?"},
		{&usage.FormTranslations, &models.FormTranslation{}, "site_id = ? AND locale_code = ?"},
		{&usage.FallbackFor, &models.SiteLocale{}, "site_id = ? AND fallback_code = ?"},
	}
	for _, count := range counts {
		if err := db.Model(count.model).Where(count.where, siteID, code).Count(count.dest).Error; err != nil {
			return LocaleUsage{}, err
		}
	}
	return usage, nil
}

// Delete removes a locale with its term, asset and form translations. It is
// blocked for the default locale, for a locale another locale falls back to,
// and while content entries use it.
func (s *LocaleService) Delete(siteID string, code string) error {
	err := s.db.Transaction(func(tx *gorm.DB) error {
		locales, err := lockSiteLocales(tx, siteID)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(locales, func(locale models.SiteLocale) bool { return locale.Code == code })
		if index < 0 {
			return gorm.ErrRecordNotFound
		}
		if locales[index].IsDefault {
			return apperror.WithCode(apperror.KindConflict, ErrCodeLocaleInUse, "the default locale cannot be deleted; make another locale the default first")
		}
		usage, err := localeUsage(tx, siteID, code)
		if err != nil {
			return err
		}
		if usage.ContentEntries > 0 || usage.FallbackFor > 0 {
			return &LocaleInUseError{Usage: usage}
		}
		return tx.Where("site_id = ? AND code = ?", siteID, code).Delete(&models.SiteLocale{}).Error
	})
	if err != nil {
		return err
	}
	s.afterChange(siteID)
	return nil
}

func (s *LocaleService) afterChange(siteID string) {
	InvalidateSiteLocaleCache(siteID)
	invalidatePublicResponseCaches(siteID)
}

// lockSiteLocales reads a site's locales under a lock on the site row, so
// concurrent locale changes on one site apply one at a time.
func lockSiteLocales(tx *gorm.DB, siteID string) ([]models.SiteLocale, error) {
	var site models.Site
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&site, "id = ?", siteID).Error; err != nil {
		return nil, err
	}
	return listSiteLocales(tx, siteID)
}

func normalizeFallback(raw *string, code string, locales []models.SiteLocale) (*string, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	fallback := strings.TrimSpace(*raw)
	if fallback == code {
		return nil, apperror.Invalid("a locale cannot fall back to itself")
	}
	if !slices.ContainsFunc(locales, func(locale models.SiteLocale) bool { return locale.Code == fallback }) {
		return nil, apperror.WithCode(apperror.KindInvalid, ErrCodeUnknownLocale, fmt.Sprintf("unknown fallback locale %q", fallback))
	}
	return &fallback, nil
}

func assertNoFallbackCycle(locales []models.SiteLocale) error {
	next := make(map[string]string, len(locales))
	for _, locale := range locales {
		if locale.FallbackCode != nil {
			next[locale.Code] = *locale.FallbackCode
		}
	}
	for start := range next {
		seen := map[string]bool{start: true}
		for current, ok := next[start]; ok; current, ok = next[current] {
			if seen[current] {
				return apperror.Invalidf("fallback chain from %s loops back on itself", start)
			}
			seen[current] = true
		}
	}
	return nil
}
