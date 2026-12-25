package services

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
)

type PublicContentFilters struct {
	Limit   int
	Offset  int
	Sort    string
	Order   string
	Include []string
	// Fields limits each item to these content fields; nil returns them all.
	Fields          []string
	FieldFilters    map[string]string
	TaxonomyFilters map[string][]string
	// Locale is the requested site locale; empty means the site default.
	Locale string
	// NoFallback serves only the requested locale instead of walking its
	// fallback chain. The zero value keeps fallback on.
	NoFallback bool
	// SkipTotal omits the count query. Total is then zero and HasMore comes
	// from fetching one extra row.
	SkipTotal bool
}

// PublicContentPage is one page of public content. Limit and Offset are the
// values the query used after normalization, so callers report the same
// paging the database applied.
type PublicContentPage struct {
	Items   []PublicContentItem
	Total   int64
	HasMore bool
	Limit   int
	Offset  int
}

type PublicContentItem struct {
	ID           string                           `json:"id"`
	TypeKey      string                           `json:"type_key"`
	Slug         string                           `json:"slug"`
	DisplayTitle string                           `json:"display_title"`
	Fields       models.JSONMap                   `json:"fields"`
	Taxonomies   map[string][]models.TaxonomyTerm `json:"taxonomies,omitempty"`
	PublishedAt  *time.Time                       `json:"published_at,omitempty"`
	UpdatedAt    time.Time                        `json:"updated_at"`
	// Locale is the locale actually served. RequestedLocale appears only
	// when the fallback chain served a different one.
	Locale             string `json:"locale"`
	RequestedLocale    string `json:"requested_locale,omitempty"`
	TranslationGroupID string `json:"translation_group_id"`
	// Author is the byline, with include=author. It is absent when the type
	// does not use bylines, the entry hides its author, or it has none.
	Author *PublicAuthor `json:"author,omitempty"`
	// Localizations lists the published translations, with include=localizations.
	Localizations []PublicLocalization `json:"localizations,omitempty"`
	// Preview describes the unpublished version a preview request served.
	Preview *PublicPreviewInfo `json:"preview,omitempty"`
}

type PublicLocalization struct {
	Locale string `json:"locale"`
	Slug   string `json:"slug"`
}

type PublicSlugLookup struct {
	Slug    string
	Include []string
	// Fields limits the item to these content fields; nil returns them all.
	Fields     []string
	Locale     string
	NoFallback bool
	// Preview, when set, serves the previewed entry's unpublished head
	// version if the slug names that entry.
	Preview *PreviewGrant

	// single reads the one entry of a single type, whatever its slug.
	single bool
}

// publicReadChain resolves the locales a public read tries, in order. It is
// computed for every type, because includes on a type that is not localized
// can still reference localized entries.
func publicReadChain(db *gorm.DB, siteID string, locale string, noFallback bool) ([]string, error) {
	set, err := LoadSiteLocaleSet(db, siteID)
	if err != nil {
		return nil, err
	}
	return set.Chain(locale, !noFallback)
}

// localeRank returns an ORDER BY expression ranking column by its position in
// chain, earlier locales first.
func localeRank(column string, chain []string) clause.Expr {
	var sql strings.Builder
	vars := make([]any, 0, len(chain))
	sql.WriteString("CASE " + column)
	for index, locale := range chain {
		sql.WriteString(" WHEN ? THEN " + strconv.Itoa(index))
		vars = append(vars, locale)
	}
	sql.WriteString(" ELSE 1000 END")
	return clause.Expr{SQL: sql.String(), Vars: vars}
}

// localeRankOrder orders by leading (when set) and then by locale rank.
// db.Order ignores a bare clause.Expr, so the expression is wrapped in an
// OrderBy; callers must not add another ORDER BY (First would replace it).
func localeRankOrder(leading string, column string, chain []string) clause.OrderBy {
	rank := localeRank(column, chain)
	if leading != "" {
		rank.SQL = leading + ", " + rank.SQL
	}
	return clause.OrderBy{Expression: rank}
}

func (s *ContentService) ListPublicContent(siteID string, typeKey string, filters PublicContentFilters) (PublicContentPage, error) {
	contentType, err := s.getPublicContentType(siteID, typeKey)
	if err != nil {
		return PublicContentPage{}, err
	}
	if !contentType.IsPublic {
		return PublicContentPage{}, gorm.ErrRecordNotFound
	}
	documentKeys, err := selectedDocumentKeys(*contentType, filters.Fields)
	if err != nil {
		return PublicContentPage{}, err
	}
	chain, err := publicReadChain(s.db, siteID, filters.Locale, filters.NoFallback)
	if err != nil {
		return PublicContentPage{}, err
	}

	limit, offset := pagination.Normalize(filters.Limit, filters.Offset, 10, pagination.MaxLimit)
	now := time.Now()

	query := s.db.Model(&models.ContentEntry{}).
		Scopes(publicEntryEligibility(siteID, now)).
		Where("content_entries.content_type_id = ?", contentType.ID)

	if contentType.IsLocalized {
		if len(chain) == 1 {
			query = query.Where("content_entries.locale_code = ?", chain[0])
		} else {
			// One variant per translation group, chosen along the chain before
			// any filter, so a translation that fails a filter never falls
			// through to another locale.
			chosen := s.db.Table("content_entries AS e").
				Select("DISTINCT ON (e.translation_group_id) e.id").
				Where("e.site_id = ? AND e.content_type_id = ? AND e.is_archived = FALSE", siteID, contentType.ID).
				Where("e.published_version_id IS NOT NULL AND e.published_at IS NOT NULL AND e.published_at <= ?", now).
				Where("e.locale_code IN ?", chain).
				Order(localeRankOrder("e.translation_group_id", "e.locale_code", chain))
			query = query.Where("content_entries.id IN (?)", chosen)
		}
	}

	for fieldKey, value := range filters.FieldFilters {
		if !contentKeyPattern.MatchString(fieldKey) {
			return PublicContentPage{}, apperror.Invalid("invalid field filter")
		}
		// The JSON key is passed as a bind parameter (not interpolated) so the
		// query is safe regardless of the key's contents.
		query = query.Where("EXISTS (SELECT 1 FROM content_versions cv WHERE cv.id = content_entries.published_version_id AND cv.document ->> ? = ?)", fieldKey, value)
	}

	for taxonomyKey, slugs := range filters.TaxonomyFilters {
		if !contentKeyPattern.MatchString(taxonomyKey) {
			return PublicContentPage{}, apperror.Invalid("invalid taxonomy filter")
		}
		if len(slugs) == 0 {
			continue
		}
		query = query.Where(`
			EXISTS (
				SELECT 1
				FROM content_version_terms cvt
				JOIN taxonomy_terms tt ON tt.id = cvt.taxonomy_term_id
				JOIN taxonomy_definitions td ON td.id = cvt.taxonomy_definition_id
				WHERE cvt.content_version_id = content_entries.published_version_id
					AND td.key = ?
					AND td.site_id = ?
					AND (
						tt.slug IN ?
						OR EXISTS (
							SELECT 1 FROM taxonomy_term_translations ttt
							WHERE ttt.taxonomy_term_id = tt.id AND ttt.locale_code IN ? AND ttt.slug IN ?
						)
					)
			)
		`, taxonomyKey, siteID, slugs, chain, slugs)
	}

	// The count shares only the filters. Sort joins are 1:1 through a foreign
	// key, so leaving them out keeps the count an index scan.
	var total int64
	if !filters.SkipTotal {
		if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return PublicContentPage{}, err
		}
	}

	sortExpression := "content_entries.published_at"
	switch filters.Sort {
	case "updated_at":
		query = query.Joins("JOIN content_versions published_sort_versions ON published_sort_versions.id = content_entries.published_version_id")
		sortExpression = "published_sort_versions.created_at"
	case "created_at":
		sortExpression = "content_entries.created_at"
	}
	order := "DESC"
	if strings.EqualFold(filters.Order, "asc") {
		order = "ASC"
	}

	fetch := limit
	if filters.SkipTotal {
		fetch++
	}
	var entries []models.ContentEntry
	// Entries can share a date, since it can be set by hand, so the id keeps
	// pages from repeating or skipping one.
	if err := query.Order(sortExpression + " " + order + ", content_entries.id " + order).Limit(fetch).Offset(offset).Find(&entries).Error; err != nil {
		return PublicContentPage{}, err
	}
	hasMore := pagination.HasMore(total, limit, offset)
	if filters.SkipTotal {
		hasMore = len(entries) > limit
		entries = entries[:min(len(entries), limit)]
	}

	publishedVersionIDs := make([]uuid.UUID, 0, len(entries))
	groupIDs := make([]uuid.UUID, 0, len(entries))
	for _, entry := range entries {
		if entry.PublishedVersionID != nil {
			publishedVersionIDs = append(publishedVersionIDs, *entry.PublishedVersionID)
		}
		groupIDs = append(groupIDs, entry.TranslationGroupID)
	}

	versionsByID, err := s.getPublicVersions(publishedVersionIDs, documentKeys)
	if err != nil {
		return PublicContentPage{}, err
	}

	taxonomiesByVersion := map[uuid.UUID]map[string][]models.TaxonomyTerm{}
	if slices.Contains(filters.Include, "taxonomies") {
		taxonomiesByVersion, err = s.getTaxonomyTermsForVersions(publishedVersionIDs)
		if err != nil {
			return PublicContentPage{}, err
		}
		if err := s.localizeTaxonomyTerms(taxonomiesByVersion, chain); err != nil {
			return PublicContentPage{}, err
		}
	}
	localizations := map[uuid.UUID][]PublicLocalization{}
	if slices.Contains(filters.Include, "localizations") {
		if localizations, err = s.publicLocalizations(siteID, groupIDs); err != nil {
			return PublicContentPage{}, err
		}
	}
	authors := map[uuid.UUID]*PublicAuthor{}
	if slices.Contains(filters.Include, publicIncludeAuthor) {
		if authors, err = s.publicAuthors(*contentType, slices.Collect(maps.Values(versionsByID))...); err != nil {
			return PublicContentPage{}, err
		}
	}
	documents := make([]map[string]interface{}, 0, len(versionsByID))
	for _, version := range versionsByID {
		documents = append(documents, selectDocumentFields(version.Document, filters.Fields))
	}
	resolveIncludes, err := s.publicIncludeResolver(siteID, *contentType, filters.Include, chain, documents...)
	if err != nil {
		return PublicContentPage{}, err
	}

	items := make([]PublicContentItem, 0, len(entries))
	for _, entry := range entries {
		if entry.PublishedVersionID == nil {
			continue
		}

		version, ok := versionsByID[*entry.PublishedVersionID]
		if !ok {
			return PublicContentPage{}, gorm.ErrRecordNotFound
		}

		fields := publicDocumentForIncludes(selectDocumentFields(version.Document, filters.Fields), filters.Include)
		if err := resolveIncludes(fields); err != nil {
			return PublicContentPage{}, err
		}

		item := newPublicContentItem(*contentType, entry, version, fields, chain)
		if slices.Contains(filters.Include, "taxonomies") {
			item.Taxonomies = taxonomiesByVersion[*entry.PublishedVersionID]
		}
		if slices.Contains(filters.Include, "localizations") {
			item.Localizations = localizations[entry.TranslationGroupID]
		}
		item.Author = authors[version.ID]

		items = append(items, item)
	}

	return PublicContentPage{Items: items, Total: total, HasMore: hasMore, Limit: limit, Offset: offset}, nil
}

func newPublicContentItem(contentType models.ContentType, entry models.ContentEntry, version models.ContentVersion, fields models.JSONMap, chain []string) PublicContentItem {
	item := PublicContentItem{
		ID:                 entry.ID.String(),
		TypeKey:            contentType.Key,
		Slug:               publicContentSlug(entry),
		DisplayTitle:       extractDisplayTitle(contentType, version.Document),
		Fields:             fields,
		PublishedAt:        entry.PublishedAt,
		UpdatedAt:          version.CreatedAt,
		Locale:             entry.LocaleCode,
		TranslationGroupID: entry.TranslationGroupID.String(),
	}
	if contentType.IsLocalized && len(chain) > 0 && entry.LocaleCode != chain[0] {
		item.RequestedLocale = chain[0]
	}
	return item
}

// GetPublicContentBySlug reads one entry by its live slug, or by one it used
// to be live under. The item always carries the current slug, so a frontend
// that asked for an old one can redirect.
func (s *ContentService) GetPublicContentBySlug(siteID string, typeKey string, lookup PublicSlugLookup) (*PublicContentItem, error) {
	lookup.single = false
	return s.getPublicItem(siteID, typeKey, lookup)
}

// GetPublicSingle reads the one entry of a single type. The lookup's slug is
// not used.
func (s *ContentService) GetPublicSingle(siteID string, typeKey string, lookup PublicSlugLookup) (*PublicContentItem, error) {
	lookup.Slug, lookup.single = "", true
	return s.getPublicItem(siteID, typeKey, lookup)
}

func (s *ContentService) getPublicItem(siteID string, typeKey string, lookup PublicSlugLookup) (*PublicContentItem, error) {
	contentType, err := s.getPublicContentType(siteID, typeKey)
	if err != nil {
		return nil, err
	}
	if !contentType.IsPublic || (lookup.single && !contentType.IsSingle) {
		return nil, gorm.ErrRecordNotFound
	}
	documentKeys, err := selectedDocumentKeys(*contentType, lookup.Fields)
	if err != nil {
		return nil, err
	}
	chain, err := publicReadChain(s.db, siteID, lookup.Locale, lookup.NoFallback)
	if err != nil {
		return nil, err
	}

	if lookup.Preview != nil {
		item, err := s.previewContent(siteID, *contentType, lookup, chain)
		if err != nil || item != nil {
			return item, err
		}
	}

	entry, err := s.findPublicEntry(siteID, *contentType, lookup, chain)
	if err != nil {
		return nil, err
	}

	if entry.PublishedVersionID == nil {
		return nil, gorm.ErrRecordNotFound
	}

	version, err := s.getPublicVersion(*entry.PublishedVersionID, documentKeys)
	if err != nil {
		return nil, err
	}
	return s.buildPublicItem(siteID, *contentType, entry, *version, lookup, chain)
}

// findPublicEntry picks the live entry a lookup names, in the first language
// of chain that has it.
func (s *ContentService) findPublicEntry(siteID string, contentType models.ContentType, lookup PublicSlugLookup, chain []string) (models.ContentEntry, error) {
	now := time.Now()
	eligible := func() *gorm.DB {
		query := s.db.Model(&models.ContentEntry{}).
			Scopes(publicEntryEligibility(siteID, now)).
			Where("content_entries.content_type_id = ?", contentType.ID)
		if contentType.IsLocalized {
			query = query.Where("content_entries.locale_code IN ?", chain)
		}
		return query
	}
	var entry models.ContentEntry
	rank := localeRank("content_entries.locale_code", chain)
	if lookup.single {
		err := eligible().Order(clause.OrderBy{Expression: rank}).Take(&entry).Error
		return entry, err
	}

	// take reads the entry named narrows to. On a localized type the slug may
	// be any translation's in the chain. It serves the one a list would, so a
	// fallback language's URL still opens the requested language when it is
	// published.
	take := func(named *gorm.DB) error {
		if !contentType.IsLocalized {
			return named.Limit(1).Take(&entry).Error
		}
		return eligible().
			Where("content_entries.translation_group_id = (?)", named.Select("content_entries.translation_group_id").Limit(1)).
			Order(clause.OrderBy{Expression: rank}).Take(&entry).Error
	}
	err := take(eligible().Where("content_entries.published_slug = ?", lookup.Slug).Order(clause.OrderBy{Expression: rank}))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// No entry is live under this slug now. The one that left it last
		// answers, in the language the reader is closest to.
		retired := rank
		retired.SQL += ", old_slug.retired_at DESC, content_entries.id"
		err = take(eligible().
			Joins("JOIN content_slug_history old_slug ON old_slug.content_entry_id = content_entries.id AND old_slug.content_type_id = content_entries.content_type_id").
			Where("old_slug.slug = ?", lookup.Slug).
			Order(clause.OrderBy{Expression: retired}))
	}
	return entry, err
}

// buildPublicItem resolves includes, taxonomies and localizations for one
// entry version.
func (s *ContentService) buildPublicItem(siteID string, contentType models.ContentType, entry models.ContentEntry, version models.ContentVersion, lookup PublicSlugLookup, chain []string) (*PublicContentItem, error) {
	include := lookup.Include
	fields := publicDocumentForIncludes(selectDocumentFields(version.Document, lookup.Fields), include)
	if err := s.resolvePublicIncludes(siteID, contentType, fields, include, chain); err != nil {
		return nil, err
	}

	item := newPublicContentItem(contentType, entry, version, fields, chain)
	if slices.Contains(include, "taxonomies") {
		terms, err := s.getTaxonomyTermsForVersions([]uuid.UUID{version.ID})
		if err != nil {
			return nil, err
		}
		if err := s.localizeTaxonomyTerms(terms, chain); err != nil {
			return nil, err
		}
		item.Taxonomies = terms[version.ID]
		if item.Taxonomies == nil {
			item.Taxonomies = map[string][]models.TaxonomyTerm{}
		}
	}
	if slices.Contains(include, "localizations") {
		localizations, err := s.publicLocalizations(siteID, []uuid.UUID{entry.TranslationGroupID})
		if err != nil {
			return nil, err
		}
		item.Localizations = localizations[entry.TranslationGroupID]
	}
	if slices.Contains(include, publicIncludeAuthor) {
		authors, err := s.publicAuthors(contentType, version)
		if err != nil {
			return nil, err
		}
		item.Author = authors[version.ID]
	}
	return &item, nil
}

func (s *ContentService) publicLocalizations(siteID string, groupIDs []uuid.UUID) (map[uuid.UUID][]PublicLocalization, error) {
	result := map[uuid.UUID][]PublicLocalization{}
	if len(groupIDs) == 0 {
		return result, nil
	}
	var rows []models.ContentEntry
	if err := s.db.Model(&models.ContentEntry{}).
		Select("content_entries.translation_group_id", "content_entries.locale_code", "content_entries.slug", "content_entries.published_slug").
		Scopes(publicEntryEligibility(siteID, time.Now())).
		Where("content_entries.translation_group_id IN ?", groupIDs).
		Order("content_entries.locale_code ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.TranslationGroupID] = append(result[row.TranslationGroupID], PublicLocalization{Locale: row.LocaleCode, Slug: publicContentSlug(row)})
	}
	return result, nil
}

// localizeTaxonomyTerms replaces each term's name, slug and description with
// the first translated value along chain, keeping the base values otherwise.
func (s *ContentService) localizeTaxonomyTerms(termsByVersion map[uuid.UUID]map[string][]models.TaxonomyTerm, chain []string) error {
	ids := map[uuid.UUID]struct{}{}
	for _, byTaxonomy := range termsByVersion {
		for _, terms := range byTaxonomy {
			for _, term := range terms {
				ids[term.ID] = struct{}{}
			}
		}
	}
	if len(ids) == 0 || len(chain) == 0 {
		return nil
	}
	termIDs := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		termIDs = append(termIDs, id)
	}
	translations, err := termTranslations(s.db, termIDs, chain)
	if err != nil {
		return err
	}
	if len(translations) == 0 {
		return nil
	}
	for _, byTaxonomy := range termsByVersion {
		for key, terms := range byTaxonomy {
			for index, term := range terms {
				byLocale := translations[term.ID]
				terms[index].Name = localizedText(chain, byLocale, func(t models.TaxonomyTermTranslation) string { return t.Name }, term.Name)
				terms[index].Slug = localizedText(chain, byLocale, func(t models.TaxonomyTermTranslation) string { return t.Slug }, term.Slug)
				terms[index].Description = localizedText(chain, byLocale, func(t models.TaxonomyTermTranslation) string { return t.Description }, term.Description)
			}
			byTaxonomy[key] = terms
		}
	}
	return nil
}

func termTranslations(db *gorm.DB, termIDs []uuid.UUID, chain []string) (map[uuid.UUID]map[string]models.TaxonomyTermTranslation, error) {
	var rows []models.TaxonomyTermTranslation
	if err := db.Where("taxonomy_term_id IN ? AND locale_code IN ?", termIDs, chain).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := map[uuid.UUID]map[string]models.TaxonomyTermTranslation{}
	for _, row := range rows {
		if result[row.TaxonomyTermID] == nil {
			result[row.TaxonomyTermID] = map[string]models.TaxonomyTermTranslation{}
		}
		result[row.TaxonomyTermID][row.LocaleCode] = row
	}
	return result, nil
}

// localizedText returns one translated value: the first locale in chain that
// fills it in, else base. Each value is picked on its own, so a translation
// that leaves one empty keeps the fallback text for it.
func localizedText[T any](chain []string, byLocale map[string]T, read func(T) string, base string) string {
	for _, code := range chain {
		if translation, ok := byLocale[code]; ok {
			if value := read(translation); value != "" {
				return value
			}
		}
	}
	return base
}

func publicContentSlug(entry models.ContentEntry) string {
	if entry.PublishedSlug != nil {
		return *entry.PublishedSlug
	}
	return entry.Slug
}
