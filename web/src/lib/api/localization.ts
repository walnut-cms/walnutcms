export interface SiteLocale {
  site_id?: string;
  /** BCP 47 code such as `en`, `fr` or `pt-BR`. */
  code: string;
  name: string;
  /** Locale a read falls back to when an entry has no version in this one. */
  fallback_code?: string | null;
  is_default: boolean;
  position?: number;
  created_at?: string;
  updated_at?: string;
}

export interface SiteLocaleInput {
  code: string;
  name?: string;
  fallback_code?: string | null;
}

/** A partial locale update. `fallback_code: null` clears the fallback. */
export interface UpdateSiteLocaleInput {
  name?: string;
  fallback_code?: string | null;
  position?: number;
}

/** What still uses a locale; content entries and fallbacks block deletion. */
export interface LocaleUsage {
  content_entries: number;
  term_translations?: number;
  asset_translations?: number;
  form_translations?: number;
  fallback_for: number;
}

/** Another locale's entry in the same translation group, on the entry page. */
export interface EntryTranslation {
  entry_id: string;
  locale: string;
  stage_key: string;
  slug?: string;
  published_slug?: string | null;
  published_at?: string | null;
  is_archived?: boolean;
  /** Its draft or live version shows older values of the shared fields. */
  shared_fields_stale?: boolean;
}

/** A translation as list rows carry it. */
export interface EntryTranslationSummary {
  entry_id: string;
  locale: string;
  stage_key?: string;
  is_archived?: boolean;
}

export type PreviewUnavailableReason =
  | 'no_preview_url'
  | 'no_preview_path'
  | 'no_api_key'
  | 'type_not_public';

/** Whether the editor's Preview button works, and if not, what is missing. */
export interface PreviewAvailability {
  available: boolean;
  reason?: PreviewUnavailableReason;
}

/** A frontend URL carrying a ten-minute preview token. */
export interface PreviewLink {
  url: string;
  expires_at: string;
}

export interface TermTranslation {
  taxonomy_term_id: string;
  locale: string;
  name: string;
  slug: string;
  description?: string;
  updated_at?: string;
}

export interface TermTranslationInput {
  name: string;
  /** Empty derives it from the name. */
  slug?: string;
  description?: string;
}

export interface AssetTranslation {
  asset_id: string;
  locale: string;
  alt_text?: string;
  caption?: string;
  updated_at?: string;
}

export interface AssetTranslationInput {
  alt_text?: string;
  caption?: string;
}

export interface FormFieldTranslation {
  label?: string;
  placeholder?: string;
  /** Option labels keyed by option value. */
  options?: Record<string, string>;
}

export interface FormTranslationContent {
  /** Translations keyed by form field name. */
  fields: Record<string, FormFieldTranslation>;
  /** The automatic reply in this language. */
  reply?: { subject?: string; body?: Record<string, unknown> };
}

export interface FormTranslation {
  form_id: string;
  locale: string;
  content: FormTranslationContent;
  updated_at?: string;
}

export type AITranslateFailureReason =
  | 'ai_request_failed'
  | 'missing_from_response'
  | 'structure_changed'
  | 'too_long'
  | 'invalid_markdown';

export interface AITranslateFailure {
  /** Field path such as `body` or `sections[2].text`. */
  path: string;
  reason: AITranslateFailureReason;
}

export interface AITranslateRequest {
  type_key: string;
  source_locale: string;
  target_locale: string;
  document: Record<string, unknown>;
  /** Only these top-level fields; empty means every translatable field. */
  field_keys?: string[];
}

export interface AITranslateResponse {
  source_locale: string;
  target_locale: string;
  /** Translated value of each top-level field, ready to review and apply. */
  fields: Record<string, unknown>;
  failed_fields: AITranslateFailure[];
}

export interface AITranslateStringsRequest {
  source_locale: string;
  target_locale: string;
  strings: Record<string, string>;
}

export interface AITranslateStringsResponse {
  source_locale: string;
  target_locale: string;
  strings: Record<string, string>;
  /** Keys that could not be translated. */
  failed: string[];
}
