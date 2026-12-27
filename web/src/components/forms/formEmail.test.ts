import { describe, expect, it } from 'vitest';
import type { FormEmailOptions, FormField } from '@/lib/api';
import {
  countRecipients,
  documentStrings,
  documentText,
  emptyFormEmail,
  formEmailErrors,
  toEmailLink,
  usedFieldKeys,
  withDocumentStrings,
} from './formEmail';

const fields: FormField[] = [
  { key: 'name', label: 'Name', type: 'text' },
  { key: 'email', label: 'Email', type: 'email' },
  { key: 'message', label: 'Message', type: 'textarea' },
];

const text = (value: string) => ({ type: 'text', text: value });
const paragraph = (...content: object[]) => ({ type: 'paragraph', content });
const body = {
  type: 'doc',
  content: [
    paragraph(
      text('Hello '),
      { ...text('{name}'), marks: [{ type: 'bold' }] },
      text(', thanks.'),
    ),
    paragraph(),
    paragraph(text('Bye')),
  ],
};

describe('formEmailErrors', () => {
  it('accepts emails that are off, whatever they hold', () => {
    const email = emptyFormEmail();
    email.notify.subject = '{gone}';
    expect(formEmailErrors(email, fields)).toEqual({});
  });

  it('names what an email that is on still needs', () => {
    const email = emptyFormEmail();
    email.notify.enabled = true;
    email.notify.subject = 'From {gone}';
    email.reply = {
      ...email.reply,
      enabled: true,
      field: 'name',
      reply_to: 'nowhere',
      subject: 'About {message}',
    };
    expect(formEmailErrors(email, fields)).toEqual({
      to: 'Add at least one recipient in To.',
      notifySubject: '{gone} is not a field of this form.',
      replyField: 'Pick an email field of this form.',
      replyTo: 'Enter an email address, such as team@example.com.',
      replySubject:
        '{message} is a long or yes/no answer, which does not fit in a sentence.',
      replyBody: 'Write a message.',
    });
  });
});

describe('usedFieldKeys', () => {
  it('collects every field an email refers to', () => {
    const email = emptyFormEmail();
    email.notify.subject = 'New {topic}';
    email.reply = { ...email.reply, field: 'email', subject: 'Hi', body };
    expect(usedFieldKeys(email)).toEqual(new Set(['topic', 'email', 'name']));
  });
});

describe('countRecipients', () => {
  it('counts a person once however often they are reached', () => {
    const options = {
      people: [
        { id: 'a', name: 'A', email: 'a@example.com', role: 'editor' },
        { id: 'b', name: 'B', email: 'b@example.com', role: 'editor' },
        { id: 'c', name: 'C', email: 'c@example.com', role: 'viewer' },
      ],
    } as FormEmailOptions;
    const { notify } = emptyFormEmail();
    notify.to = [{ type: 'role', value: 'editor' }];
    notify.cc = [
      { type: 'user', value: 'a' },
      { type: 'address', value: 'B@example.com' },
    ];
    notify.bcc = [{ type: 'address', value: 'out@example.org' }];
    expect(countRecipients(notify, options)).toBe(3);
  });
});

describe('toEmailLink', () => {
  it.each([
    ['example.com/help', 'https://example.com/help'],
    ['http://example.com', 'http://example.com/'],
    ['team@example.com', 'mailto:team@example.com'],
    ['mailto:team@example.com', 'mailto:team@example.com'],
  ])('turns %s into %s', (input, expected) => {
    expect(toEmailLink(input)).toBe(expected);
  });

  it.each(['', 'javascript:alert(1)', '/contact', 'data:text/html,x'])(
    'refuses %s',
    (input) => {
      expect(toEmailLink(input)).toBeNull();
    },
  );
});

describe('document strings', () => {
  it('replaces the text and keeps the formatting and the spaces', () => {
    expect(documentStrings(body)).toEqual([
      'Hello',
      '{name}',
      ', thanks.',
      'Bye',
    ]);
    const translated = withDocumentStrings(body, [
      'Bonjour',
      '{name}',
      ', merci.',
      'Au revoir',
    ]);
    expect(documentText(translated)).toBe(
      'Bonjour {name}, merci.\n\nAu revoir',
    );
    expect(JSON.stringify(translated)).toContain('"marks":[{"type":"bold"}]');
    // The source stays as it was.
    expect(documentText(body)).toContain('Hello');
  });
});
