import { BracketsCurly } from '@phosphor-icons/react';
import { useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import type { FormField } from '@/lib/api';
import { cn } from '@/lib/utils';
import {
  ANSWER_TOKEN,
  ANSWER_TOKEN_CLASS,
  MAX_SUBJECT_LENGTH,
} from './formEmail';
import { InsertAnswerMenu } from './InsertAnswerMenu';

/** An email subject that can contain the visitor's answers as `{field_key}`. */
export function SubjectInput({
  id,
  value,
  onChange,
  fields,
  placeholder,
  invalid,
  describedBy,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  fields: FormField[];
  placeholder?: string;
  invalid?: boolean;
  describedBy?: string;
}) {
  const { t } = useTranslation('forms');
  const input = useRef<HTMLInputElement>(null);
  const highlight = useRef<HTMLDivElement>(null);

  const insert = (token: string) => {
    const element = input.current;
    const start = element?.selectionStart ?? value.length;
    const end = element?.selectionEnd ?? start;
    onChange(value.slice(0, start) + token + value.slice(end));
    // The caret can only move once the new text is in the input.
    requestAnimationFrame(() => {
      element?.setSelectionRange(start + token.length, start + token.length);
    });
  };

  // An input cannot style part of its text, so a copy of the text lies over
  // it with only the backgrounds of the answers visible.
  const parts = value.split(ANSWER_TOKEN);
  return (
    <div className="relative">
      <Input
        ref={input}
        id={id}
        value={value}
        maxLength={MAX_SUBJECT_LENGTH}
        placeholder={placeholder}
        className="pr-10"
        aria-invalid={invalid ? true : undefined}
        aria-describedby={describedBy}
        onChange={(event) => onChange(event.target.value)}
        onScroll={(event) => {
          if (highlight.current) {
            highlight.current.scrollLeft = event.currentTarget.scrollLeft;
          }
        }}
      />
      <div
        ref={highlight}
        aria-hidden="true"
        className="pointer-events-none absolute inset-y-0 left-0 right-10 flex items-center overflow-hidden whitespace-pre border border-transparent pl-3 text-base text-transparent md:text-sm"
      >
        <span>
          {parts.map((part, index) =>
            // Splitting on a pattern with a group puts each key at an odd index.
            index % 2 === 1 ? (
              <span
                key={index}
                className={cn(ANSWER_TOKEN_CLASS, 'text-transparent')}
              >{`{${part}}`}</span>
            ) : (
              part
            ),
          )}
        </span>
      </div>
      <InsertAnswerMenu
        fields={fields}
        onInsert={insert}
        onClosed={() => input.current?.focus()}
      >
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          className="absolute inset-y-0 right-1.5 my-auto text-muted-foreground hover:text-foreground"
          aria-label={t('emails.insertAnswer')}
        >
          <BracketsCurly />
        </Button>
      </InsertAnswerMenu>
    </div>
  );
}
