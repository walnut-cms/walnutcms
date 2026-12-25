import type { User } from './auth';
import type {
  EntryTranslation,
  EntryTranslationSummary,
  PreviewAvailability,
} from './localization';

export interface ContentOption {
  label: string;
  value: string;
}

export interface ContentBlock {
  key: string;
  label: string;
  fields: ContentField[];
}

export interface ContentField {
  key: string;
  label: string;
  type:
    | 'text'
    | 'textarea'
    | 'rich_text'
    | 'number'
    | 'boolean'
    | 'date'
    | 'datetime'
    | 'json'
    | 'select'
    | 'media'
    | 'reference'
    | 'block_list';
  required?: boolean;
  multiple?: boolean;
  options?: ContentOption[];
  allowed_types?: string[];
  blocks?: ContentBlock[];
  /** Guidance shown to editors under the field label. */
  help_text?: string;
  /** Value a new entry takes when it is created without this field. */
  default_value?: unknown;
  /** Inclusive bounds for number fields. */
  min?: number;
  max?: number;
  /** Character length bounds for text and textarea fields. */
  min_length?: number;
  max_length?: number;
  /** RE2 regular expression for text and textarea fields. */
  pattern?: string;
  /**
   * On a translatable type, the field holds one value for every language;
   * saving it in one language updates the others.
   */
  shared?: boolean;
}

export interface ContentSchema {
  fields: ContentField[];
}

export interface WorkflowStage {
  id?: string;
  workflow_definition_id?: string;
  key: string;
  name: string;
  position: number;
  color?: string;
  is_initial?: boolean;
  is_final?: boolean;
}

export interface WorkflowTransition {
  id?: string;
  workflow_definition_id?: string;
  key: string;
  name: string;
  from_stage_key: string;
  to_stage_key: string;
  allowed_roles: string[];
  requires_schedule?: boolean;
}

export interface WorkflowDefinition {
  id?: string;
  site_id?: string;
  key: string;
  name: string;
  description?: string;
  is_system?: boolean;
  stages: WorkflowStage[];
  transitions: WorkflowTransition[];
  created_at?: string;
  updated_at?: string;
}

export interface TaxonomyDefinition {
  id: string;
  site_id: string;
  key: string;
  name: string;
  description?: string;
  mode: 'flat' | 'hierarchical';
  is_system: boolean;
  created_at: string;
  updated_at: string;
}

export interface TaxonomyTerm {
  id: string;
  taxonomy_definition_id: string;
  site_id: string;
  parent_id: string | null;
  name: string;
  slug: string;
  description?: string;
  created_at: string;
  updated_at: string;
}

export interface ContentTypeTaxonomyBinding {
  id?: string;
  content_type_id?: string;
  taxonomy_definition_id?: string;
  taxonomy_key?: string;
  is_required?: boolean;
  is_multiple?: boolean;
  position?: number;
  taxonomy_definition?: TaxonomyDefinition;
}

/** Key of the taxonomy a binding points at, whichever form the API sent. */
export function bindingTaxonomyKey(
  binding: ContentTypeTaxonomyBinding,
): string {
  return binding.taxonomy_definition?.key || binding.taxonomy_key || '';
}

export interface ContentType {
  id: string;
  site_id: string;
  workflow_definition_id?: string | null;
  key: string;
  name: string;
  description?: string;
  schema: ContentSchema | Record<string, unknown>;
  title_field: string;
  slug_field: string;
  is_public: boolean;
  is_system: boolean;
  /** Entries are written once per language and linked as translations. */
  is_localized?: boolean;
  /** The type holds one entry, such as a home page. */
  is_single?: boolean;
  /** Readers can see who an entry is by. */
  bylines_enabled?: boolean;
  /**
   * Frontend path of an entry, with {slug}, {id}, {locale} and {type}
   * placeholders. Empty turns preview off for the type.
   */
  preview_path?: string;
  workflow?: WorkflowDefinition;
  taxonomies?: ContentTypeTaxonomyBinding[];
  created_at: string;
  updated_at: string;
}

export interface ContentEntry {
  id: string;
  site_id: string;
  content_type_id: string;
  slug: string;
  published_slug?: string | null;
  display_title: string;
  current_stage_key: string;
  draft_version_id?: string | null;
  published_version_id?: string | null;
  scheduled_version_id?: string | null;
  /** The date readers see: one set by hand, or the first publish. */
  published_at?: string | null;
  first_published_at?: string | null;
  last_published_at?: string | null;
  scheduled_at?: string | null;
  author_id?: string | null;
  is_archived: boolean;
  archived_at?: string | null;
  created_by?: string | null;
  updated_by?: string | null;
  reviewed_by?: string | null;
  reviewed_at?: string | null;
  created_at: string;
  updated_at: string;
  content_type?: ContentType;
  /** Resolved display name of the author, supplied by list endpoints. */
  author_name?: string;
  locale?: string;
  translation_group_id?: string;
  /** Every entry of the translation group, this one included (list rows). */
  translations?: EntryTranslationSummary[] | null;
}

export type ContentVersionSummary = Pick<
  ContentVersion,
  | 'id'
  | 'version_number'
  | 'transition_kind'
  | 'stage_key'
  | 'created_by'
  | 'created_via'
  | 'created_at'
>;

export interface ContentVersion {
  id: string;
  site_id: string;
  content_entry_id: string;
  version_number: number;
  transition_kind: string;
  stage_key: string;
  document: Record<string, unknown>;
  taxonomy_snapshot: Record<string, string[]>;
  author_id?: string | null;
  /** Readers may see the author when the type uses bylines. */
  show_author?: boolean;
  /** Public date set by hand; empty uses the first publish. */
  published_at?: string | null;
  created_by?: string | null;
  /** The AI app that wrote this version through MCP, on the user's behalf. */
  created_via?: string;
  created_at: string;
  user?: User;
}

export interface AuthorOption {
  id: string;
  name: string;
  avatar_url?: string;
}

export interface ContentEntryDetail {
  entry: ContentEntry;
  /** Who the draft is by, even when they can no longer be picked. */
  author?: AuthorOption | null;
  content_type: ContentType;
  draft_version?: ContentVersion | null;
  published_version?: ContentVersion | null;
  scheduled_version?: ContentVersion | null;
  draft_taxonomies?: Record<string, TaxonomyTerm[]>;
  published_taxonomies?: Record<string, TaxonomyTerm[]>;
  scheduled_taxonomies?: Record<string, TaxonomyTerm[]>;
  taxonomy_bindings: ContentTypeTaxonomyBinding[];
  /** Every entry of the translation group, this one included, in site order. */
  translations?: EntryTranslation[] | null;
  /** This entry's draft or live version holds older shared values. */
  shared_fields_stale?: boolean;
  /** Whether the Preview button works; only the entry read fills it. */
  preview?: PreviewAvailability;
}

export interface VersionComparison {
  base_version: ContentVersion;
  target_version: ContentVersion;
  changed_field_keys: string[];
  changed_taxonomy_keys: string[];
  changed_settings: ('author' | 'show_author' | 'published_at')[];
  base_taxonomies: Record<string, TaxonomyTerm[]>;
  target_taxonomies: Record<string, TaxonomyTerm[]>;
}
