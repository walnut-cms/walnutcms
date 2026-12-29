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
  /** Present only for people who may manage forms. */
  email?: FormEmail;
}

/** Who a notification goes to: a role key, a user ID or an address. */
export interface FormEmailTarget {
  type: 'role' | 'user' | 'address';
  value: string;
}

export interface FormEmailNotify {
  enabled: boolean;
  /** Empty uses the built-in subject. */
  subject: string;
  include_answers: boolean;
  to: FormEmailTarget[];
  cc: FormEmailTarget[];
  bcc: FormEmailTarget[];
}

export interface FormEmailReply {
  enabled: boolean;
  /** Key of the email field that holds the visitor's address. */
  field: string;
  reply_to: string;
  subject: string;
  /** A TipTap document; empty when nothing was written. */
  body: Record<string, unknown>;
}

/** What a form emails when someone submits it. */
export interface FormEmail {
  notify: FormEmailNotify;
  reply: FormEmailReply;
}

export interface FormEmailOptions {
  sender: {
    /** False while the email plugin is off, when nothing is sent. */
    available: boolean;
    /** The site sends through its own email setup. */
    own: boolean;
    from_email: string;
  };
  roles: { key: string; name: string }[];
  people: { id: string; name: string; email: string; role: string }[];
}

/** One of a form's emails as it is being edited. */
export interface FormEmailDraft {
  kind: 'notify' | 'reply';
  name: string;
  schema: FormSchema;
  email: FormEmail;
}

export interface RenderedEmail {
  subject: string;
  html: string;
}

export interface EmailTestResult {
  sent_to: string;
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

/** Accepted answers per field key. Checkbox answers are `true` or `false`. */
export type FormAnswerFilters = Record<string, string[]>;

/** What narrows a form's responses, on screen and in an export. */
export interface FormResponseFilters {
  search: string;
  filter: FormResponseReadFilter;
  /** Only responses submitted in this site language. */
  locale?: string;
  answers: FormAnswerFilters;
}

/** The columns of an export. */
export interface FormExportColumns {
  /** Keys of the form fields to include. */
  fields: string[];
  include: ('submitted_at' | 'locale')[];
}
