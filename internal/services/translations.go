package services

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// TranslationService manages the per-locale text of taxonomy terms, assets
// and forms. The rows themselves hold the base values.
type TranslationService struct {
	db *gorm.DB
}

func NewTranslationService(db *gorm.DB) *TranslationService {
	return &TranslationService{db: db}
}

func (s *TranslationService) requireLocale(siteID string, locale string) error {
	set, err := LoadSiteLocaleSet(s.db, siteID)
	if err != nil {
		return err
	}
	if !set.Has(locale) {
		return apperror.WithCode(apperror.KindInvalid, ErrCodeUnknownLocale, fmt.Sprintf("unknown locale %q", locale))
	}
	return nil
}

func (s *TranslationService) afterChange(siteID string) {
	invalidatePublicResponseCaches(siteID)
}

type TermTranslationInput struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
}

func (s *TranslationService) termInTaxonomy(siteID string, taxonomyKey string, termID string) (*models.TaxonomyTerm, error) {
	id, err := parseResourceID(termID, "term")
	if err != nil {
		return nil, err
	}
	var term models.TaxonomyTerm
	if err := s.db.Where("id = ? AND site_id = ?", id, siteID).
		Where("taxonomy_definition_id IN (?)", s.db.Model(&models.TaxonomyDefinition{}).Select("id").Where("site_id = ? AND key = ?", siteID, taxonomyKey)).
		First(&term).Error; err != nil {
		return nil, err
	}
	return &term, nil
}

func (s *TranslationService) ListTermTranslations(siteID string, taxonomyKey string, termID string) ([]models.TaxonomyTermTranslation, error) {
	term, err := s.termInTaxonomy(siteID, taxonomyKey, termID)
	if err != nil {
		return nil, err
	}
	var rows []models.TaxonomyTermTranslation
	err = s.db.Where("taxonomy_term_id = ?", term.ID).Order("locale_code ASC").Find(&rows).Error
	return rows, err
}

func (s *TranslationService) PutTermTranslation(siteID string, taxonomyKey string, termID string, locale string, input TermTranslationInput) (*models.TaxonomyTermTranslation, error) {
	term, err := s.termInTaxonomy(siteID, taxonomyKey, termID)
	if err != nil {
		return nil, err
	}
	if err := s.requireLocale(siteID, locale); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, apperror.Invalid("name is required")
	}
	slug := SanitizeSlug(strings.TrimSpace(input.Slug))
	if slug == "" {
		slug = SanitizeSlug(name)
	}
	if slug == "" {
		slug = term.Slug
	}
	now := time.Now()
	row := models.TaxonomyTermTranslation{
		TaxonomyTermID: term.ID, LocaleCode: locale, SiteID: siteID, TaxonomyDefinitionID: term.TaxonomyDefinitionID,
		Name: name, Slug: slug, Description: strings.TrimSpace(input.Description), CreatedAt: now, UpdatedAt: now,
	}
	err = s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "taxonomy_term_id"}, {Name: "locale_code"}},
		DoUpdates: clause.AssignmentColumns([]string{"name", "slug", "description", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		if database.IsUniqueViolation(err) {
			return nil, apperror.Conflictf("another term in this taxonomy already uses the slug %s in %s", slug, locale)
		}
		return nil, err
	}
	s.afterChange(siteID)
	return &row, nil
}

func (s *TranslationService) DeleteTermTranslation(siteID string, taxonomyKey string, termID string, locale string) error {
	term, err := s.termInTaxonomy(siteID, taxonomyKey, termID)
	if err != nil {
		return err
	}
	if err := s.db.Where("taxonomy_term_id = ? AND locale_code = ?", term.ID, locale).Delete(&models.TaxonomyTermTranslation{}).Error; err != nil {
		return err
	}
	s.afterChange(siteID)
	return nil
}

type AssetTranslationInput struct {
	AltText string `json:"alt_text"`
	Caption string `json:"caption"`
}

func (s *TranslationService) assetInSite(siteID string, assetID string) (*models.Asset, error) {
	id, err := parseResourceID(assetID, "asset")
	if err != nil {
		return nil, err
	}
	var asset models.Asset
	if err := s.db.Select("id", "site_id", "alt_text", "caption").Where("id = ? AND site_id = ? AND deletion_pending = FALSE", id, siteID).First(&asset).Error; err != nil {
		return nil, err
	}
	return &asset, nil
}

func (s *TranslationService) ListAssetTranslations(siteID string, assetID string) ([]models.AssetTranslation, error) {
	asset, err := s.assetInSite(siteID, assetID)
	if err != nil {
		return nil, err
	}
	var rows []models.AssetTranslation
	err = s.db.Where("asset_id = ?", asset.ID).Order("locale_code ASC").Find(&rows).Error
	return rows, err
}

func (s *TranslationService) PutAssetTranslation(siteID string, assetID string, locale string, input AssetTranslationInput) (*models.AssetTranslation, error) {
	asset, err := s.assetInSite(siteID, assetID)
	if err != nil {
		return nil, err
	}
	if err := s.requireLocale(siteID, locale); err != nil {
		return nil, err
	}
	now := time.Now()
	row := models.AssetTranslation{
		AssetID: asset.ID, LocaleCode: locale, SiteID: siteID,
		AltText: strings.TrimSpace(input.AltText), Caption: strings.TrimSpace(input.Caption), CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "asset_id"}, {Name: "locale_code"}},
		DoUpdates: clause.AssignmentColumns([]string{"alt_text", "caption", "updated_at"}),
	}).Create(&row).Error; err != nil {
		return nil, err
	}
	s.afterChange(siteID)
	return &row, nil
}

func (s *TranslationService) DeleteAssetTranslation(siteID string, assetID string, locale string) error {
	asset, err := s.assetInSite(siteID, assetID)
	if err != nil {
		return err
	}
	if err := s.db.Where("asset_id = ? AND locale_code = ?", asset.ID, locale).Delete(&models.AssetTranslation{}).Error; err != nil {
		return err
	}
	s.afterChange(siteID)
	return nil
}

// FormFieldTranslation is the visitor-facing text of one form field in one
// locale. Empty values fall back along the chain to the base values.
type FormFieldTranslation struct {
	Label       string            `json:"label,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
}

// FormReplyTranslation is the automatic reply in one locale. Empty values
// fall back like a field's.
type FormReplyTranslation struct {
	Subject string                 `json:"subject,omitempty"`
	Body    map[string]interface{} `json:"body,omitempty"`
}

// FormTranslationContent is the stored shape of form_translations.content.
type FormTranslationContent struct {
	Fields map[string]FormFieldTranslation `json:"fields"`
	Reply  FormReplyTranslation            `json:"reply,omitzero"`
}

func (s *TranslationService) formInSite(siteID string, formID string) (*models.Form, error) {
	id, err := parseResourceID(formID, "form")
	if err != nil {
		return nil, err
	}
	var form models.Form
	if err := s.db.Where("id = ? AND site_id = ?", id, siteID).First(&form).Error; err != nil {
		return nil, err
	}
	return &form, nil
}

func (s *TranslationService) ListFormTranslations(siteID string, formID string) ([]models.FormTranslation, error) {
	form, err := s.formInSite(siteID, formID)
	if err != nil {
		return nil, err
	}
	var rows []models.FormTranslation
	err = s.db.Where("form_id = ?", form.ID).Order("locale_code ASC").Find(&rows).Error
	return rows, err
}

// PutFormTranslation stores one locale's text. Every field key and option
// value must exist in the form's schema, so a translation cannot add fields.
func (s *TranslationService) PutFormTranslation(siteID string, formID string, locale string, content FormTranslationContent) (*models.FormTranslation, error) {
	form, err := s.formInSite(siteID, formID)
	if err != nil {
		return nil, err
	}
	if err := s.requireLocale(siteID, locale); err != nil {
		return nil, err
	}
	schema, err := ParseFormSchema(form.Schema)
	if err != nil {
		return nil, err
	}
	fields := make(map[string]FormField, len(schema.Fields))
	for _, field := range schema.Fields {
		fields[field.Key] = field
	}
	cleaned := map[string]any{}
	for key, translation := range content.Fields {
		field, ok := fields[key]
		if !ok {
			return nil, apperror.Invalidf("form has no field %q", key)
		}
		entry := map[string]any{}
		if label := strings.TrimSpace(translation.Label); label != "" {
			entry["label"] = label
		}
		if placeholder := strings.TrimSpace(translation.Placeholder); placeholder != "" {
			entry["placeholder"] = placeholder
		}
		if len(translation.Options) > 0 {
			options := map[string]any{}
			for value, label := range translation.Options {
				if !slices.ContainsFunc(field.Options, func(option FormFieldOption) bool { return option.Value == value }) {
					return nil, apperror.Invalidf("field %q has no option %q", key, value)
				}
				if label = strings.TrimSpace(label); label != "" {
					options[value] = label
				}
			}
			if len(options) > 0 {
				entry["options"] = options
			}
		}
		if len(entry) > 0 {
			cleaned[key] = entry
		}
	}
	stored := models.JSONMap{"fields": cleaned}
	subject, body, err := normalizeReplyText(content.Reply.Subject, content.Reply.Body)
	if err != nil {
		return nil, err
	}
	if err := checkReplyPlaceholders(subject, body, schema); err != nil {
		return nil, err
	}
	reply := map[string]any{}
	if subject != "" {
		reply["subject"] = subject
	}
	if strings.TrimSpace(emailDocumentText(body)) != "" {
		reply["body"] = body
	}
	if len(reply) > 0 {
		stored["reply"] = reply
	}
	now := time.Now()
	row := models.FormTranslation{
		FormID: form.ID, LocaleCode: locale, SiteID: siteID,
		Content: stored, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "form_id"}, {Name: "locale_code"}},
		DoUpdates: clause.AssignmentColumns([]string{"content", "updated_at"}),
	}).Create(&row).Error; err != nil {
		return nil, err
	}
	s.afterChange(siteID)
	return &row, nil
}

func (s *TranslationService) DeleteFormTranslation(siteID string, formID string, locale string) error {
	form, err := s.formInSite(siteID, formID)
	if err != nil {
		return err
	}
	if err := s.db.Where("form_id = ? AND locale_code = ?", form.ID, locale).Delete(&models.FormTranslation{}).Error; err != nil {
		return err
	}
	s.afterChange(siteID)
	return nil
}

// PublicFormField is one field of a public form definition, with labels in
// the requested locale.
type PublicFormField struct {
	Key         string            `json:"key"`
	Type        string            `json:"type"`
	Required    bool              `json:"required"`
	Label       string            `json:"label"`
	Placeholder string            `json:"placeholder,omitempty"`
	Options     []FormFieldOption `json:"options,omitempty"`
}

type PublicFormDefinition struct {
	ID                   string            `json:"id"`
	Slug                 string            `json:"slug"`
	Name                 string            `json:"name"`
	Locale               string            `json:"locale"`
	AcceptingSubmissions bool              `json:"accepting_submissions"`
	HoneypotField        string            `json:"honeypot_field,omitempty"`
	Fields               []PublicFormField `json:"fields"`
}

// GetPublicFormDefinition returns a form's fields with each label,
// placeholder and option label taken from the first locale in chain that
// translates it, else from the form itself.
func GetPublicFormDefinition(db *gorm.DB, siteID string, formIDParam string, locale string, noFallback bool) (*PublicFormDefinition, error) {
	form, err := findPublicForm(db, siteID, formIDParam)
	if err != nil {
		return nil, err
	}
	chain, err := publicReadChain(db, siteID, locale, noFallback)
	if err != nil {
		return nil, err
	}
	schema, err := ParseFormSchema(form.Schema)
	if err != nil {
		return nil, err
	}
	byLocale, err := loadFormTranslations(db, form.ID, chain)
	if err != nil {
		return nil, err
	}
	pick := func(fieldKey string, read func(FormFieldTranslation) string, base string) string {
		return localizedText(chain, byLocale, func(content FormTranslationContent) string {
			return read(content.Fields[fieldKey])
		}, base)
	}

	definition := &PublicFormDefinition{
		ID: form.ID.String(), Slug: form.Slug, Name: form.Name, AcceptingSubmissions: form.IsActive,
		Fields: make([]PublicFormField, 0, len(schema.Fields)),
	}
	if len(chain) > 0 {
		definition.Locale = chain[0]
	}
	if honeypot, ok := form.Settings["honeypot_field"].(string); ok {
		definition.HoneypotField = honeypot
	}
	for _, field := range schema.Fields {
		item := PublicFormField{
			Key: field.Key, Type: field.Type, Required: field.Required,
			Label:       pick(field.Key, func(t FormFieldTranslation) string { return t.Label }, field.Label),
			Placeholder: pick(field.Key, func(t FormFieldTranslation) string { return t.Placeholder }, field.Placeholder),
		}
		for _, option := range field.Options {
			value := option.Value
			item.Options = append(item.Options, FormFieldOption{
				Value: value,
				Label: pick(field.Key, func(t FormFieldTranslation) string { return t.Options[value] }, option.Label),
			})
		}
		definition.Fields = append(definition.Fields, item)
	}
	return definition, nil
}

// loadFormTranslations returns the form's translations by locale, for the
// locales in chain.
func loadFormTranslations(db *gorm.DB, formID uuid.UUID, chain []string) (map[string]FormTranslationContent, error) {
	var rows []models.FormTranslation
	if err := db.Where("form_id = ? AND locale_code IN ?", formID, chain).Find(&rows).Error; err != nil {
		return nil, err
	}
	byLocale := map[string]FormTranslationContent{}
	for _, row := range rows {
		content, err := decodeFormTranslation(row.Content)
		if err != nil {
			return nil, err
		}
		byLocale[row.LocaleCode] = content
	}
	return byLocale, nil
}

func decodeFormTranslation(raw models.JSONMap) (FormTranslationContent, error) {
	content := FormTranslationContent{Fields: map[string]FormFieldTranslation{}}
	fields, _ := raw["fields"].(map[string]any)
	for key, value := range fields {
		entry, ok := value.(map[string]any)
		if !ok {
			return content, errors.New("invalid form translation")
		}
		translation := FormFieldTranslation{}
		translation.Label, _ = entry["label"].(string)
		translation.Placeholder, _ = entry["placeholder"].(string)
		if options, ok := entry["options"].(map[string]any); ok {
			translation.Options = map[string]string{}
			for optionValue, label := range options {
				if text, ok := label.(string); ok {
					translation.Options[optionValue] = text
				}
			}
		}
		content.Fields[key] = translation
	}
	if reply, ok := raw["reply"].(map[string]any); ok {
		content.Reply.Subject, _ = reply["subject"].(string)
		content.Reply.Body, _ = reply["body"].(map[string]any)
	}
	return content, nil
}
