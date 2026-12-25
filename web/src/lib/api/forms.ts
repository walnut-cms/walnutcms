export type FormFieldType =
  | 'text'
  | 'textarea'
  | 'email'
  | 'phone'
  | 'number'
  | 'select'
  | 'checkbox'
  | 'date';

export interface FormFieldOption {
  label: string;
  value: string;
}

export interface FormField {
  key: string;
  label: string;
  type: FormFieldType;
  required?: boolean;
  placeholder?: string;
  options?: FormFieldOption[];
}

export interface FormSchema {
  fields: FormField[];
}

export interface Form {
  id: string;
  site_id: string;
  name: string;
  slug: string;
  description?: string;
  is_active: boolean;
  schema?: FormSchema;
  settings?: Record<string, unknown>;
  created_at: string;
  updated_at: string;
  response_count?: number;
  /** Responses nobody on the team has read yet. */
  unread_count?: number;
}

export interface FormResponse {
  id: string;
  form_id: string;
  site_id: string;
  payload: Record<string, unknown>;
  meta?: Record<string, unknown>;
  is_spam: boolean;
  submitted_at: string;
  /** When someone on the team first read it; null while unread. */
  read_at: string | null;
  /** Site language the visitor submitted in, when the frontend sent one. */
  locale?: string | null;
}

/** Which responses a list shows; read state is shared by the team. */
export type FormResponseReadFilter = 'all' | 'unread';
