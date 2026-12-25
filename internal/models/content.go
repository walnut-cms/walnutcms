package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type WorkflowDefinition struct {
	ID          uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID      string    `json:"site_id" gorm:"not null;uniqueIndex:idx_workflow_definitions_site_key,priority:1"`
	Key         string    `json:"key" gorm:"not null;uniqueIndex:idx_workflow_definitions_site_key,priority:2"`
	Name        string    `json:"name" gorm:"not null"`
	Description string    `json:"description,omitempty" gorm:"not null;default:''"`
	IsSystem    bool      `json:"is_system" gorm:"not null;default:false"`
	CreatedAt   time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"not null"`

	Stages      []WorkflowStage      `json:"stages,omitempty" gorm:"foreignKey:WorkflowDefinitionID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Transitions []WorkflowTransition `json:"transitions,omitempty" gorm:"foreignKey:WorkflowDefinitionID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Site        Site                 `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (WorkflowDefinition) TableName() string {
	return "workflow_definitions"
}

type WorkflowStage struct {
	ID                   uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	WorkflowDefinitionID uuid.UUID `json:"workflow_definition_id" gorm:"type:uuid;not null;uniqueIndex:idx_workflow_stages_definition_key,priority:1;uniqueIndex:idx_workflow_stages_definition_position,priority:1"`
	Key                  string    `json:"key" gorm:"not null;uniqueIndex:idx_workflow_stages_definition_key,priority:2"`
	Name                 string    `json:"name" gorm:"not null"`
	Position             int       `json:"position" gorm:"not null;uniqueIndex:idx_workflow_stages_definition_position,priority:2"`
	Color                string    `json:"color,omitempty" gorm:"not null;default:''"`
	IsInitial            bool      `json:"is_initial" gorm:"not null;default:false"`
	IsFinal              bool      `json:"is_final" gorm:"not null;default:false"`
	CreatedAt            time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt            time.Time `json:"updated_at" gorm:"not null"`
}

func (WorkflowStage) TableName() string {
	return "workflow_stages"
}

type WorkflowTransition struct {
	ID                   uuid.UUID       `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	WorkflowDefinitionID uuid.UUID       `json:"workflow_definition_id" gorm:"type:uuid;not null;uniqueIndex:idx_workflow_transitions_definition_key,priority:1"`
	Key                  string          `json:"key" gorm:"not null;uniqueIndex:idx_workflow_transitions_definition_key,priority:2"`
	Name                 string          `json:"name" gorm:"not null"`
	FromStageKey         string          `json:"from_stage_key" gorm:"not null"`
	ToStageKey           string          `json:"to_stage_key" gorm:"not null"`
	AllowedRoles         JSONStringSlice `json:"allowed_roles" gorm:"type:jsonb;not null;default:'[]'"`
	RequiresSchedule     bool            `json:"requires_schedule" gorm:"not null;default:false"`
	CreatedAt            time.Time       `json:"created_at" gorm:"not null"`
	UpdatedAt            time.Time       `json:"updated_at" gorm:"not null"`
}

func (WorkflowTransition) TableName() string {
	return "workflow_transitions"
}

type TaxonomyMode string

const (
	TaxonomyModeHierarchical TaxonomyMode = "hierarchical"
	TaxonomyModeFlat         TaxonomyMode = "flat"
)

type TaxonomyDefinition struct {
	ID          uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID      string    `json:"site_id" gorm:"not null;uniqueIndex:idx_taxonomy_definitions_site_key,priority:1"`
	Key         string    `json:"key" gorm:"not null;uniqueIndex:idx_taxonomy_definitions_site_key,priority:2"`
	Name        string    `json:"name" gorm:"not null"`
	Description string    `json:"description,omitempty" gorm:"not null;default:''"`
	Mode        string    `json:"mode" gorm:"not null;check:chk_taxonomy_definitions_mode,mode IN ('hierarchical', 'flat')"`
	IsSystem    bool      `json:"is_system" gorm:"not null;default:false"`
	CreatedAt   time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"not null"`

	Terms []TaxonomyTerm `json:"terms,omitempty" gorm:"foreignKey:TaxonomyDefinitionID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Site  Site           `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (TaxonomyDefinition) TableName() string {
	return "taxonomy_definitions"
}

type TaxonomyTerm struct {
	ID                   uuid.UUID  `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	TaxonomyDefinitionID uuid.UUID  `json:"taxonomy_definition_id" gorm:"type:uuid;not null;uniqueIndex:idx_taxonomy_terms_taxonomy_slug,priority:1"`
	SiteID               string     `json:"site_id" gorm:"not null;index"`
	ParentID             *uuid.UUID `json:"parent_id,omitempty" gorm:"type:uuid;index:idx_taxonomy_terms_parent"`
	Name                 string     `json:"name" gorm:"not null"`
	Slug                 string     `json:"slug" gorm:"not null;uniqueIndex:idx_taxonomy_terms_taxonomy_slug,priority:2"`
	Description          string     `json:"description,omitempty" gorm:"not null;default:''"`
	CreatedAt            time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt            time.Time  `json:"updated_at" gorm:"not null"`

	// Deleting a parent moves its children to the top level.
	Parent *TaxonomyTerm `json:"-" gorm:"foreignKey:ParentID;constraint:OnDelete:SET NULL"`
	Site   Site          `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (TaxonomyTerm) TableName() string {
	return "taxonomy_terms"
}

type ContentType struct {
	ID                   uuid.UUID  `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey;uniqueIndex:idx_content_types_id_single,priority:1"`
	SiteID               string     `json:"site_id" gorm:"not null;uniqueIndex:idx_content_types_site_key,priority:1"`
	WorkflowDefinitionID *uuid.UUID `json:"workflow_definition_id,omitempty" gorm:"type:uuid"`
	Key                  string     `json:"key" gorm:"not null;uniqueIndex:idx_content_types_site_key,priority:2"`
	Name                 string     `json:"name" gorm:"not null"`
	Description          string     `json:"description,omitempty" gorm:"not null;default:''"`
	Schema               JSONMap    `json:"schema" gorm:"type:jsonb;not null;default:'{\"fields\":[]}'"`
	TitleField           string     `json:"title_field" gorm:"not null;default:'title'"`
	SlugField            string     `json:"slug_field" gorm:"not null;default:'title'"`
	IsPublic             bool       `json:"is_public" gorm:"not null"`
	IsSystem             bool       `json:"is_system" gorm:"not null;default:false"`
	// IsLocalized lets entries of this type have one translation per site
	// locale. Entries of other types ignore the requested locale on read.
	IsLocalized bool `json:"is_localized" gorm:"not null;default:false"`
	// IsSingle marks a type that holds one piece of content, such as a home
	// page or site settings, instead of a list of entries. A localized single
	// type still has one entry per locale.
	IsSingle bool `json:"is_single" gorm:"not null;default:false;uniqueIndex:idx_content_types_id_single,priority:2"`
	// BylinesEnabled lets the public API return the author of an entry, unless
	// the entry hides it.
	BylinesEnabled bool `json:"bylines_enabled" gorm:"not null;default:false"`
	// PreviewPath is the frontend page path for an entry, such as
	// "/{locale}/articles/{slug}". Empty means the type has no page to preview.
	PreviewPath string    `json:"preview_path" gorm:"not null;default:''"`
	CreatedAt   time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"not null"`

	Workflow   *WorkflowDefinition   `json:"workflow,omitempty" gorm:"foreignKey:WorkflowDefinitionID"`
	Taxonomies []ContentTypeTaxonomy `json:"taxonomies,omitempty" gorm:"foreignKey:ContentTypeID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Site       Site                  `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (ContentType) TableName() string {
	return "content_types"
}

type ContentTypeTaxonomy struct {
	ID                   uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	ContentTypeID        uuid.UUID `json:"content_type_id" gorm:"type:uuid;not null;index:idx_content_type_taxonomies_type,priority:1;uniqueIndex:idx_content_type_taxonomies_type_taxonomy,priority:1"`
	TaxonomyDefinitionID uuid.UUID `json:"taxonomy_definition_id" gorm:"type:uuid;not null;uniqueIndex:idx_content_type_taxonomies_type_taxonomy,priority:2"`
	IsRequired           bool      `json:"is_required" gorm:"not null;default:false"`
	IsMultiple           bool      `json:"is_multiple" gorm:"not null"`
	Position             int       `json:"position" gorm:"not null;default:0;index:idx_content_type_taxonomies_type,priority:2"`
	CreatedAt            time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt            time.Time `json:"updated_at" gorm:"not null"`

	TaxonomyDefinition TaxonomyDefinition `json:"taxonomy_definition" gorm:"foreignKey:TaxonomyDefinitionID"`
}

func (ContentTypeTaxonomy) TableName() string {
	return "content_type_taxonomies"
}

// ContentTranslationGroup links the per-locale entries that translate one
// piece of content. SharedDocument holds the canonical values of the type's
// shared fields, which are the same in every locale.
type ContentTranslationGroup struct {
	ID            uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey;uniqueIndex:idx_content_translation_groups_id_type,priority:1"`
	SiteID        string    `json:"site_id" gorm:"not null;index"`
	ContentTypeID uuid.UUID `json:"content_type_id" gorm:"type:uuid;not null;index;uniqueIndex:idx_content_translation_groups_id_type,priority:2;uniqueIndex:idx_content_translation_groups_single,where:is_single"`
	// IsSingle repeats the type's value. The composite foreign key keeps the
	// two equal, and the partial unique index then allows a single type only
	// one group.
	IsSingle        bool       `json:"-" gorm:"not null;default:false"`
	SharedDocument  JSONMap    `json:"shared_document" gorm:"type:jsonb;not null;default:'{}'"`
	SharedUpdatedAt *time.Time `json:"shared_updated_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at" gorm:"not null"`

	ContentType ContentType `json:"-" gorm:"foreignKey:ContentTypeID,IsSingle;references:ID,IsSingle;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Site        Site        `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (ContentTranslationGroup) TableName() string {
	return "content_translation_groups"
}

type ContentEntry struct {
	ID            uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey;index:idx_content_entries_list,priority:5,sort:desc;index:idx_content_entries_recent,priority:4,sort:desc;index:idx_content_entries_scheduled,priority:2"`
	SiteID        string    `json:"site_id" gorm:"not null;index:idx_content_entries_type_stage,priority:1;index:idx_content_entries_stage,priority:1;index:idx_content_entries_published,priority:1;uniqueIndex:idx_content_entries_site_type_slug,priority:1;uniqueIndex:idx_content_entries_site_type_published_slug,priority:1;index:idx_content_entries_list,priority:1;index:idx_content_entries_recent,priority:1;index:idx_content_entries_author,priority:1"`
	ContentTypeID uuid.UUID `json:"content_type_id" gorm:"type:uuid;not null;index:idx_content_entries_type_stage,priority:2;index:idx_content_entries_published,priority:2;uniqueIndex:idx_content_entries_site_type_slug,priority:2;uniqueIndex:idx_content_entries_site_type_published_slug,priority:2;index:idx_content_entries_list,priority:2;index:idx_content_entries_author,priority:2"`
	// LocaleCode is the site locale this entry is written in. Slugs are unique
	// per locale, so translations may share a slug. The indexes put the locale
	// last, because reads of a type that is not localized, or that span several
	// locales, do not filter on one.
	LocaleCode string `json:"locale" gorm:"column:locale_code;not null;index:idx_content_entries_published,priority:4;uniqueIndex:idx_content_entries_site_type_slug,priority:4;uniqueIndex:idx_content_entries_site_type_published_slug,priority:4;index:idx_content_entries_list,priority:6;uniqueIndex:idx_content_entries_group_locale,priority:2"`
	// TranslationGroupID links the translations of one piece of content. Every
	// entry has a group, including entries of types that are not localized.
	TranslationGroupID uuid.UUID  `json:"translation_group_id" gorm:"type:uuid;not null;uniqueIndex:idx_content_entries_group_locale,priority:1"`
	Slug               string     `json:"slug" gorm:"not null;uniqueIndex:idx_content_entries_site_type_slug,priority:3;index:idx_content_entries_slug_trgm,type:gin,expression:slug gin_trgm_ops"`
	PublishedSlug      *string    `json:"published_slug,omitempty" gorm:"uniqueIndex:idx_content_entries_site_type_published_slug,priority:3,where:published_slug IS NOT NULL"`
	DisplayTitle       string     `json:"display_title,omitempty" gorm:"not null;default:'';index:idx_content_entries_title_trgm,type:gin,expression:display_title gin_trgm_ops"`
	CurrentStageKey    string     `json:"current_stage_key" gorm:"not null;default:'draft';index:idx_content_entries_stage,priority:2;index:idx_content_entries_type_stage,priority:4"`
	DraftVersionID     *uuid.UUID `json:"draft_version_id,omitempty" gorm:"type:uuid;index:idx_content_entries_draft_version"`
	PublishedVersionID *uuid.UUID `json:"published_version_id,omitempty" gorm:"type:uuid;index:idx_content_entries_published_version,where:published_version_id IS NOT NULL"`
	ScheduledVersionID *uuid.UUID `json:"scheduled_version_id,omitempty" gorm:"type:uuid;index:idx_content_entries_scheduled_version,where:scheduled_version_id IS NOT NULL"`
	// PublishedAt is the date readers see: the one set by hand on the live
	// version, else FirstPublishedAt. FirstPublishedAt and LastPublishedAt
	// record when the entry really was published, first and most recently.
	PublishedAt      *time.Time `json:"published_at,omitempty" gorm:"index:idx_content_entries_published,priority:3,sort:desc,where:published_version_id IS NOT NULL AND is_archived = FALSE"`
	FirstPublishedAt *time.Time `json:"first_published_at,omitempty"`
	LastPublishedAt  *time.Time `json:"last_published_at,omitempty"`
	ScheduledAt      *time.Time `json:"scheduled_at,omitempty" gorm:"index:idx_content_entries_scheduled,priority:1,where:scheduled_version_id IS NOT NULL"`
	IsArchived       bool       `json:"is_archived" gorm:"not null;default:false;index:idx_content_entries_stage,priority:3;index:idx_content_entries_type_stage,priority:3;index:idx_content_entries_list,priority:3;index:idx_content_entries_recent,priority:2"`
	ArchivedAt       *time.Time `json:"archived_at,omitempty"`
	// AuthorID is who the content is by. It starts as the creator and can be
	// changed. This is the working value; readers see the author recorded on
	// the published version.
	AuthorID   *string    `json:"author_id,omitempty" gorm:"type:uuid;index:idx_content_entries_author,priority:3"`
	CreatedBy  *string    `json:"created_by,omitempty" gorm:"type:uuid"`
	UpdatedBy  *string    `json:"updated_by,omitempty" gorm:"type:uuid;index:idx_content_entries_editor,priority:1"`
	ReviewedBy *string    `json:"reviewed_by,omitempty" gorm:"type:uuid"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	// VersionSequence allocates content_versions.version_number under row lock.
	VersionSequence int64     `json:"-" gorm:"not null;default:0"`
	CreatedAt       time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt       time.Time `json:"updated_at" gorm:"not null;index:idx_content_entries_list,priority:4,sort:desc;index:idx_content_entries_recent,priority:3,sort:desc;index:idx_content_entries_editor,priority:2,sort:desc"`

	// NO ACTION keeps entries from being deleted with their content type. The
	// check runs at statement end, so site deletion may still remove both.
	ContentType ContentType `json:"content_type" gorm:"foreignKey:ContentTypeID;constraint:OnDelete:NO ACTION"`
	// The composite keys keep every entry of a group on the group's content
	// type, and every entry on a locale its site defines. NO ACTION on the
	// locale is checked at statement end, so site deletion still removes both.
	TranslationGroup *ContentTranslationGroup `json:"-" gorm:"foreignKey:TranslationGroupID,ContentTypeID;references:ID,ContentTypeID;constraint:OnDelete:CASCADE"`
	Locale           *SiteLocale              `json:"-" gorm:"foreignKey:SiteID,LocaleCode;references:SiteID,Code;constraint:OnUpdate:CASCADE,OnDelete:NO ACTION"`
	DraftVersion     *ContentVersion          `json:"draft_version,omitempty" gorm:"foreignKey:DraftVersionID;constraint:OnDelete:SET NULL"`
	PublishedVersion *ContentVersion          `json:"published_version,omitempty" gorm:"foreignKey:PublishedVersionID;constraint:OnDelete:SET NULL"`
	ScheduledVersion *ContentVersion          `json:"scheduled_version,omitempty" gorm:"foreignKey:ScheduledVersionID;constraint:OnDelete:SET NULL"`
	Versions         []ContentVersion         `json:"versions,omitempty" gorm:"foreignKey:ContentEntryID;constraint:OnDelete:CASCADE"`
	Site             Site                     `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Author           *User                    `json:"-" gorm:"foreignKey:AuthorID;constraint:OnDelete:SET NULL"`
	Creator          *User                    `json:"-" gorm:"foreignKey:CreatedBy;constraint:OnDelete:SET NULL"`
	Updater          *User                    `json:"-" gorm:"foreignKey:UpdatedBy;constraint:OnDelete:SET NULL"`
	Reviewer         *User                    `json:"-" gorm:"foreignKey:ReviewedBy;constraint:OnDelete:SET NULL"`

	// AuthorName is a non-persisted display name resolved from AuthorID for
	// list responses. It is not a column (gorm:"-") and is omitted when empty.
	AuthorName string `json:"author_name,omitempty" gorm:"-"`
	// Translations summarizes the entry's translation group for list
	// responses. It is not a column.
	Translations []EntryTranslationSummary `json:"translations,omitempty" gorm:"-"`
}

// EntryTranslationSummary is one locale of a translation group in an entry
// list row.
type EntryTranslationSummary struct {
	EntryID    uuid.UUID `json:"entry_id"`
	Locale     string    `json:"locale"`
	StageKey   string    `json:"stage_key"`
	IsArchived bool      `json:"is_archived"`
}

func (ContentEntry) TableName() string {
	return "content_entries"
}

type ContentVersion struct {
	ID               uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID           string    `json:"site_id" gorm:"not null;index"`
	ContentEntryID   uuid.UUID `json:"content_entry_id" gorm:"type:uuid;not null;uniqueIndex:idx_content_versions_entry_version,priority:1"`
	VersionNumber    int       `json:"version_number" gorm:"not null;uniqueIndex:idx_content_versions_entry_version,priority:2"`
	TransitionKind   string    `json:"transition_kind" gorm:"not null;default:'save'"`
	StageKey         string    `json:"stage_key" gorm:"not null"`
	Document         JSONMap   `json:"document" gorm:"type:jsonb;not null;default:'{}'"`
	TaxonomySnapshot JSONMap   `json:"taxonomy_snapshot" gorm:"type:jsonb;not null;default:'{}'"`
	// AuthorID and ShowAuthor are the byline of this version, and PublishedAt
	// a public date set by hand. They are versioned so that changing them on a
	// live entry shows only once it is published again.
	AuthorID    *string    `json:"author_id,omitempty" gorm:"type:uuid"`
	ShowAuthor  bool       `json:"show_author" gorm:"not null"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	CreatedBy   *string    `json:"created_by,omitempty" gorm:"type:uuid"`
	// CreatedVia names the connected AI app that wrote this version for
	// CreatedBy, or is empty when the user wrote it in the dashboard.
	CreatedVia string    `json:"created_via,omitempty" gorm:"type:text;not null;default:''"`
	CreatedAt  time.Time `json:"created_at" gorm:"not null"`

	Terms  []ContentVersionTerm `json:"terms,omitempty" gorm:"foreignKey:ContentVersionID;constraint:OnDelete:CASCADE"`
	User   *User                `json:"user,omitempty" gorm:"foreignKey:CreatedBy;constraint:OnDelete:SET NULL"`
	Author *User                `json:"-" gorm:"foreignKey:AuthorID;constraint:OnDelete:SET NULL"`
	Site   Site                 `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (ContentVersion) TableName() string {
	return "content_versions"
}

type ContentVersionTerm struct {
	ContentVersionID     uuid.UUID `json:"content_version_id" gorm:"type:uuid;primaryKey"`
	TaxonomyDefinitionID uuid.UUID `json:"taxonomy_definition_id" gorm:"type:uuid;not null;index:idx_content_version_terms_taxonomy"`
	TaxonomyTermID       uuid.UUID `json:"taxonomy_term_id" gorm:"type:uuid;primaryKey;index:idx_content_version_terms_term"`

	TaxonomyDefinition TaxonomyDefinition `json:"taxonomy_definition" gorm:"foreignKey:TaxonomyDefinitionID;constraint:OnDelete:CASCADE"`
	TaxonomyTerm       TaxonomyTerm       `json:"taxonomy_term" gorm:"foreignKey:TaxonomyTermID;constraint:OnDelete:CASCADE"`
}

func (ContentVersionTerm) TableName() string {
	return "content_version_terms"
}

// ContentVersionAsset records that a version uses an asset, in a media field
// or by its URL in text. It answers where an asset is used. Deleting the asset
// removes the row, while the version's document keeps the id.
type ContentVersionAsset struct {
	ContentVersionID uuid.UUID `json:"content_version_id" gorm:"type:uuid;primaryKey"`
	AssetID          uuid.UUID `json:"asset_id" gorm:"type:uuid;primaryKey;index:idx_content_version_assets_asset"`

	ContentVersion ContentVersion `json:"-" gorm:"foreignKey:ContentVersionID;constraint:OnDelete:CASCADE"`
	Asset          Asset          `json:"-" gorm:"foreignKey:AssetID;constraint:OnDelete:CASCADE"`
}

func (ContentVersionAsset) TableName() string {
	return "content_version_assets"
}

// ContentVersionReference records that a version points at another entry
// through a reference field.
type ContentVersionReference struct {
	ContentVersionID uuid.UUID `json:"content_version_id" gorm:"type:uuid;primaryKey"`
	ContentEntryID   uuid.UUID `json:"content_entry_id" gorm:"type:uuid;primaryKey;index:idx_content_version_references_entry"`

	ContentVersion ContentVersion `json:"-" gorm:"foreignKey:ContentVersionID;constraint:OnDelete:CASCADE"`
	ContentEntry   ContentEntry   `json:"-" gorm:"foreignKey:ContentEntryID;constraint:OnDelete:CASCADE"`
}

func (ContentVersionReference) TableName() string {
	return "content_version_references"
}

// ContentSlugHistory keeps the slugs an entry used to be published under, so
// that old links still find it. Several entries may have used one slug.
type ContentSlugHistory struct {
	ContentTypeID  uuid.UUID `json:"content_type_id" gorm:"type:uuid;primaryKey"`
	Slug           string    `json:"slug" gorm:"primaryKey"`
	ContentEntryID uuid.UUID `json:"content_entry_id" gorm:"type:uuid;primaryKey;index:idx_content_slug_history_entry"`
	// RetiredAt is when the entry stopped using the slug.
	RetiredAt time.Time `json:"retired_at" gorm:"not null"`

	ContentType  ContentType  `json:"-" gorm:"foreignKey:ContentTypeID;constraint:OnDelete:CASCADE"`
	ContentEntry ContentEntry `json:"-" gorm:"foreignKey:ContentEntryID;constraint:OnDelete:CASCADE"`
}

func (ContentSlugHistory) TableName() string {
	return "content_slug_history"
}

type ContentSchema struct {
	Fields []ContentField `json:"fields"`
}

type ContentField struct {
	Key          string          `json:"key"`
	Label        string          `json:"label"`
	Type         string          `json:"type"`
	Required     bool            `json:"required,omitempty"`
	Multiple     bool            `json:"multiple,omitempty"`
	Options      []ContentOption `json:"options,omitempty"`
	AllowedTypes []string        `json:"allowed_types,omitempty"`
	Blocks       []ContentBlock  `json:"blocks,omitempty"`
	// Shared marks a top-level field of a localized type as the same in every
	// locale, such as an event date. Its value lives on the translation group.
	Shared bool `json:"shared,omitempty"`

	// HelpText is shown to editors under the field label.
	HelpText string `json:"help_text,omitempty"`
	// DefaultValue fills the field when a new entry is created without it.
	DefaultValue any `json:"default_value,omitempty"`
	// Min and Max bound number fields (inclusive).
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// MinLength and MaxLength bound text and textarea fields, in characters.
	MinLength *int `json:"min_length,omitempty"`
	MaxLength *int `json:"max_length,omitempty"`
	// Pattern is an RE2 regular expression that text and textarea values must
	// match. It is unanchored: use ^ and $ to match the whole value.
	Pattern string `json:"pattern,omitempty"`
}

type ContentOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type ContentBlock struct {
	Key    string         `json:"key"`
	Label  string         `json:"label"`
	Fields []ContentField `json:"fields"`
}

func (c ContentType) DecodeSchema() (ContentSchema, error) {
	var schema ContentSchema
	payload, err := json.Marshal(c.Schema)
	if err != nil {
		return schema, err
	}

	if len(payload) == 0 || string(payload) == "null" {
		return ContentSchema{Fields: []ContentField{}}, nil
	}

	if err := json.Unmarshal(payload, &schema); err != nil {
		return schema, err
	}

	if schema.Fields == nil {
		schema.Fields = []ContentField{}
	}

	return schema, nil
}
