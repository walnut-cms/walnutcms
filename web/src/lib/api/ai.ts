export type AIOperation =
  | 'rewrite'
  | 'expand'
  | 'shorten'
  | 'tone'
  | 'grammar'
  | 'metadata'
  | 'title_suggestions'
  | 'excerpt'
  | 'seo'
  | 'slug'
  | 'outline'
  | 'draft_from_brief';

export interface AISuggestion {
  id: string;
  label: string;
  text: string;
}

export interface AIOutlineSection {
  heading: string;
  bullets: string[];
}

export interface AIGenerateRequest {
  type_key: string;
  entry_id?: string;
  operation: AIOperation;
  field_key?: string;
  selected_text?: string;
  document: Record<string, unknown>;
  taxonomy_term_ids: Record<string, string[]>;
  brief?: string;
  tone?: 'professional' | 'casual' | 'urgent';
  candidate_count?: number;
}

export interface AIGenerateResponse {
  operation: AIOperation;
  suggestions: AISuggestion[];
  fields: Record<string, unknown>;
  taxonomy_term_ids: Record<string, string[]>;
  outline: AIOutlineSection[];
  draft: {
    blocks?: Array<{
      type: 'heading' | 'paragraph' | 'bullet_list';
      level?: number;
      text?: string;
      items?: string[];
    }>;
  };
}
