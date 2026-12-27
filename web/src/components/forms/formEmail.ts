import { i18n } from '@/i18n';
import type {
  FormEmail,
  FormEmailNotify,
  FormEmailOptions,
  FormField,
} from '@/lib/api';

/** Matches `{field_key}`, which an email replaces with the visitor's answer. */
export const ANSWER_TOKEN = /\{([a-z0-9_]+)\}/g;

/** How an answer token looks while it is being edited. */
export const ANSWER_TOKEN_CLASS = 'rounded bg-violet/10 text-violet';

/** The most characters the server accepts in an email subject. */
export const MAX_SUBJECT_LENGTH = 200;

export function emptyFormEmail(): FormEmail {
  return {
    notify: {
      enabled: false,
      subject: '',
      include_answers: true,
      to: [],
      cc: [],
      bcc: [],
    },
    reply: { enabled: false, field: '', reply_to: '', subject: '', body: {} },
  };
}

/** Long text and checkbox answers do not fit in a sentence. */
function canInsertAnswer(field: FormField) {
  return field.type !== 'textarea' && field.type !== 'checkbox';
}

export function insertableFields(fields: FormField[]) {
  return fields.filter((field) => field.key && canInsertAnswer(field));
}

type DocumentNode = { type?: string; text?: string; content?: DocumentNode[] };

/** A document's text, one line per paragraph. */
export function documentText(document: Record<string, unknown>): string {
  const walk = (node: DocumentNode): string =>
    (node.text ?? '') +
    (node.content ?? []).map(walk).join('') +
    (node.type === 'paragraph' || node.type === 'hardBreak' ? '\n' : '');
  return walk(document as DocumentNode).trim();
}

/** The nodes of a copy of `document` that hold more than spaces, in order. */
function copyTextNodes(document: Record<string, unknown>) {
  const copy = structuredClone(document) as DocumentNode;
  const nodes: (DocumentNode & { text: string })[] = [];
  const walk = (node: DocumentNode) => {
    if (node.text?.trim()) nodes.push(node as DocumentNode & { text: string });
    node.content?.forEach(walk);
  };
  walk(copy);
  return { copy: copy as Record<string, unknown>, nodes };
}

/** A document's pieces of text, to translate one by one. */
export function documentStrings(document: Record<string, unknown>) {
  return copyTextNodes(document).nodes.map((node) => node.text.trim());
}

/** The document with its pieces of text replaced, keeping the formatting. */
export function withDocumentStrings(
  document: Record<string, unknown>,
  strings: string[],
) {
  const { copy, nodes } = copyTextNodes(document);
  nodes.forEach((node, index) => {
    // The spaces around a piece separate it from the next, such as a bold one.
    const [, before, after] = /^(\s*).*?(\s*)$/s.exec(node.text) ?? [];
    node.text = `${before}${strings[index].trim()}${after}`;
  });
  return copy;
}

const answerKeys = (text: string) =>
  [...text.matchAll(ANSWER_TOKEN)].map((match) => match[1]);

/** The fields a form's emails refer to, whose keys must not change by themselves. */
export function usedFieldKeys({ notify, reply }: FormEmail): Set<string> {
  return new Set(
    [
      reply.field,
      ...answerKeys(notify.subject),
      ...answerKeys(reply.subject),
      ...answerKeys(documentText(reply.body)),
    ].filter(Boolean),
  );
}

export function isEmailAddress(value: string) {
  return /^[^\s@<>,;]+@[^\s@<>,;]+\.[^\s@<>,;]+$/.test(value);
}

/**
 * The address for a link in an email, or null when it could not work there:
 * a relative link has no page to start from.
 */
export function toEmailLink(input: string): string | null {
  const typed = input.trim();
  if (!typed || typed.startsWith('/')) return null;
  const hasScheme = /^[a-z][a-z0-9+.-]*:/i.test(typed);
  if (!hasScheme && isEmailAddress(typed)) return `mailto:${typed}`;
  const candidate = hasScheme ? typed : `https://${typed}`;
  try {
    const url = new URL(candidate);
    return ['http:', 'https:', 'mailto:'].includes(url.protocol)
      ? url.href
      : null;
  } catch {
    return null;
  }
}

export interface FormEmailErrors {
  to?: string;
  notifySubject?: string;
  replyField?: string;
  replyTo?: string;
  replySubject?: string;
  replyBody?: string;
}

/** Checks the emails that are on the way the server will. */
export function formEmailErrors(
  { notify, reply }: FormEmail,
  fields: FormField[],
): FormEmailErrors {
  const t = i18n.getFixedT(null, 'forms', 'emails.errors');
  const tokenError = (text: string) => {
    for (const key of answerKeys(text)) {
      const field = fields.find((candidate) => candidate.key === key);
      if (!field) return t('unknownField', { token: `{${key}}` });
      if (!canInsertAnswer(field)) return t('longField', { token: `{${key}}` });
    }
    return undefined;
  };

  const errors: FormEmailErrors = {};
  if (notify.enabled) {
    if (notify.to.length === 0) errors.to = t('noRecipient');
    errors.notifySubject = tokenError(notify.subject);
  }
  if (reply.enabled) {
    const body = documentText(reply.body);
    if (
      !fields.some(
        (field) => field.key === reply.field && field.type === 'email',
      )
    ) {
      errors.replyField = t('noField');
    }
    if (reply.reply_to.trim() && !isEmailAddress(reply.reply_to.trim())) {
      errors.replyTo = t('badAddress');
    }
    errors.replySubject = reply.subject.trim()
      ? tokenError(reply.subject)
      : t('noSubject');
    errors.replyBody = body ? tokenError(body) : t('noMessage');
  }
  return errors;
}

/** How many people a notification reaches today. */
export function countRecipients(
  { to, cc, bcc }: FormEmailNotify,
  { people }: FormEmailOptions,
) {
  const addresses = [...to, ...cc, ...bcc].flatMap(({ type, value }) => {
    if (type === 'address') return [value];
    return people
      .filter((person) => (type === 'role' ? person.role : person.id) === value)
      .map((person) => person.email);
  });
  return new Set(addresses.map((address) => address.toLowerCase())).size;
}
