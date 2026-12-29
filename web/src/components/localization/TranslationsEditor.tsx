import {
  PencilSimple,
  Plus,
  Sparkle,
  Spinner,
  Trash,
} from '@phosphor-icons/react';
import { type ReactNode, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { RowAction, RowActions } from '@/components/ui/row-action';
import { Textarea } from '@/components/ui/textarea';
import { translateStringsWithAI } from '@/hooks/useLocalization';
import type { SiteLocale } from '@/lib/api';
import { cn, errorMessage } from '@/lib/utils';

/** One translatable text of a term, asset or form. */
export type TranslatableText = {
  key: string;
  label: string;
  multiline?: boolean;
  mono?: boolean;
  /** A translation with any text must have this one. */
  required?: boolean;
  /** Shown under the input, such as what an empty one does. */
  hint?: string;
  /** Texts sharing a group are listed under its name, such as a form field. */
  group?: string;
  /** For a value that is a document rather than plain text. */
  document?: DocumentText;
};

type DocumentText = {
  render: (control: {
    id: string;
    value: string;
    invalid: boolean;
    onChange: (value: string) => void;
  }) => ReactNode;
  /** The value's plain texts, in order, which the AI translates. */
  strings: (value: string) => string[];
  /** The value with those texts replaced. */
  withStrings: (value: string, strings: string[]) => string;
};

export type TextTranslation = {
  locale: string;
  values: Record<string, string>;
};

type TranslationsEditorProps = {
  siteId: string;
  locales: SiteLocale[];
  texts: TranslatableText[];
  /** The default texts, used wherever a language has no translation. */
  base: Record<string, string>;
  translations: TextTranslation[];
  loading?: boolean;
  /** Without permission to change them, translations are only listed. */
  readOnly?: boolean;
  aiAvailable: boolean;
  onSave: (locale: string, values: Record<string, string>) => Promise<unknown>;
  onRemove: (locale: string) => Promise<unknown>;
};

/**
 * The text of a term, asset or form in each of the site's languages. Each
 * language is one row; editing opens its texts under the row, with the
 * default text as each input's placeholder. Several rows can be open at
 * once, so opening one never discards what was typed in another.
 */
export function TranslationsEditor({
  siteId,
  locales,
  texts,
  base,
  translations,
  loading = false,
  readOnly = false,
  aiAvailable,
  onSave,
  onRemove,
}: TranslationsEditorProps) {
  const { t } = useTranslation(['common']);
  const [editing, setEditing] = useState<string[]>([]);
  const openRow = (locale: string) =>
    setEditing((current) => [...current, locale]);
  const closeRow = (locale: string) =>
    setEditing((current) => current.filter((code) => code !== locale));
  const byLocale = new Map(
    translations.map((translation) => [translation.locale, translation]),
  );

  if (loading) {
    return (
      <p className="text-sm text-muted-foreground">
        {t('translations.loading')}
      </p>
    );
  }

  return (
    <ul className="divide-y divide-border rounded-lg border border-border">
      {locales.map((locale) => {
        const translation = byLocale.get(locale.code);
        const open = editing.includes(locale.code);
        return (
          <li key={locale.code}>
            <div className="flex items-center gap-3 px-3 py-2">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5">
                <span className="text-sm font-medium">{locale.name}</span>
                <code className="font-mono text-xs text-muted-foreground">
                  {locale.code}
                </code>
                <span className="text-xs text-muted-foreground">
                  {translation
                    ? t('translations.translated')
                    : t('translations.usesDefault')}
                </span>
              </div>
              {!readOnly && !open && (
                <RowActions>
                  <RowAction
                    label={
                      translation
                        ? t('translations.editIn', { name: locale.name })
                        : t('translations.addIn', { name: locale.name })
                    }
                    onClick={() => openRow(locale.code)}
                  >
                    {translation ? <PencilSimple /> : <Plus />}
                  </RowAction>
                  {translation && (
                    <RowAction
                      label={t('translations.removeIn', { name: locale.name })}
                      destructive
                      onClick={() =>
                        void onRemove(locale.code).then(
                          () => toast.success(t('translations.removed')),
                          (error) =>
                            toast.error(
                              errorMessage(
                                error,
                                t('translations.removeFailed'),
                              ),
                            ),
                        )
                      }
                    >
                      <Trash />
                    </RowAction>
                  )}
                </RowActions>
              )}
            </div>
            {open && (
              <TranslationForm
                siteId={siteId}
                locale={locale}
                sourceLocale={
                  locales.find((candidate) => candidate.is_default)?.code ??
                  locale.code
                }
                texts={texts}
                base={base}
                initial={translation?.values ?? {}}
                aiAvailable={aiAvailable}
                onCancel={() => closeRow(locale.code)}
                onSave={async (values) => {
                  // Without any text the language uses the default again.
                  if (Object.values(values).some((value) => value.trim())) {
                    await onSave(locale.code, values);
                    toast.success(
                      t('translations.saved', { name: locale.name }),
                    );
                  } else if (translation) {
                    await onRemove(locale.code);
                    toast.success(t('translations.removed'));
                  }
                  closeRow(locale.code);
                }}
              />
            )}
          </li>
        );
      })}
    </ul>
  );
}

function TranslationForm({
  siteId,
  locale,
  sourceLocale,
  texts,
  base,
  initial,
  aiAvailable,
  onCancel,
  onSave,
}: {
  siteId: string;
  locale: SiteLocale;
  sourceLocale: string;
  texts: TranslatableText[];
  base: Record<string, string>;
  initial: Record<string, string>;
  aiAvailable: boolean;
  onCancel: () => void;
  onSave: (values: Record<string, string>) => Promise<void>;
}) {
  const { t } = useTranslation(['common']);
  const [values, setValues] = useState<Record<string, string>>(initial);
  const [saving, setSaving] = useState(false);
  const [translating, setTranslating] = useState(false);
  const [failed, setFailed] = useState<Set<string>>(() => new Set());
  const [showMissing, setShowMissing] = useState(false);
  // Texts typed in since the AI request began, which its answer must not replace.
  const editedWhileTranslating = useRef(new Set<string>());
  const idFor = (key: string) =>
    `translation-${locale.code}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`;

  // Only texts with default text to start from are sent to the AI.
  const translateWithAI = async () => {
    const sources = texts.filter((text) => base[text.key]?.trim());
    if (sources.length === 0) return;
    const partsOf = (text: TranslatableText) =>
      text.document?.strings(base[text.key]) ?? [base[text.key]];
    const partKey = (text: TranslatableText, index: number) =>
      text.document ? `${text.key}.${index}` : text.key;
    const strings = Object.fromEntries(
      sources.flatMap((text) =>
        partsOf(text).map((part, index) => [partKey(text, index), part]),
      ),
    );
    editedWhileTranslating.current.clear();
    setTranslating(true);
    try {
      const result = await translateStringsWithAI(siteId, {
        source_locale: sourceLocale,
        target_locale: locale.code,
        strings,
      });
      const edited = new Set(editedWhileTranslating.current);
      const translated: Record<string, string> = {};
      const missed: string[] = [];
      for (const text of sources) {
        if (edited.has(text.key)) continue;
        const parts = partsOf(text).map(
          (_, index) => result.strings[partKey(text, index)],
        );
        if (parts.some((part) => part === undefined)) {
          missed.push(text.key);
        } else {
          translated[text.key] =
            text.document?.withStrings(base[text.key], parts) ?? parts[0];
        }
      }
      setValues((current) => ({ ...current, ...translated }));
      setFailed(new Set(missed));
      if (missed.length > 0) {
        toast.warning(t('translations.aiPartial', { count: missed.length }));
      }
    } catch (error) {
      toast.error(errorMessage(error, t('translations.aiFailed')));
    } finally {
      setTranslating(false);
    }
  };

  const hasText = Object.values(values).some((value) => value.trim());
  const isMissing = (text: TranslatableText) =>
    Boolean(text.required) && hasText && !values[text.key]?.trim();

  const save = async () => {
    if (texts.some(isMissing)) {
      setShowMissing(true);
      return;
    }
    setSaving(true);
    try {
      await onSave(values);
    } catch (error) {
      toast.error(errorMessage(error, t('translations.saveFailed')));
    } finally {
      setSaving(false);
    }
  };

  let lastGroup: string | undefined;
  return (
    <div className="space-y-3 border-t border-border bg-muted/30 px-3 py-3">
      {texts.map((text) => {
        const id = idFor(text.key);
        const showGroup = text.group !== undefined && text.group !== lastGroup;
        lastGroup = text.group;
        const Control = text.multiline ? Textarea : Input;
        const error = failed.has(text.key)
          ? t('translations.aiFieldFailed')
          : showMissing && isMissing(text)
            ? t('translations.required', { field: text.label })
            : undefined;
        const change = (value: string) => {
          editedWhileTranslating.current.add(text.key);
          setValues((current) => ({ ...current, [text.key]: value }));
        };
        return (
          <div key={text.key} className="space-y-1.5">
            {showGroup && (
              <p className="pt-1 text-xs font-medium text-muted-foreground">
                {text.group}
              </p>
            )}
            <Label htmlFor={id}>{text.label}</Label>
            {text.document ? (
              text.document.render({
                id,
                value: values[text.key] ?? '',
                invalid: Boolean(error),
                onChange: change,
              })
            ) : (
              <Control
                id={id}
                value={values[text.key] ?? ''}
                placeholder={base[text.key] || undefined}
                className={cn(
                  text.mono && 'font-mono text-sm',
                  text.multiline && 'min-h-16 resize-none',
                )}
                aria-invalid={error ? true : undefined}
                onChange={(event) => change(event.target.value)}
              />
            )}
            {error ? (
              <p className="text-xs text-destructive">{error}</p>
            ) : (
              text.hint && (
                <p className="text-xs text-muted-foreground">{text.hint}</p>
              )
            )}
          </div>
        );
      })}
      <p className="text-xs text-muted-foreground">
        {t('translations.placeholderHint')}
      </p>
      <div className="flex flex-wrap items-center justify-end gap-2">
        {aiAvailable && locale.code !== sourceLocale && (
          <Button
            variant="ghost"
            size="sm"
            className="mr-auto"
            onClick={() => void translateWithAI()}
            disabled={translating || saving}
          >
            {translating ? (
              <Spinner className="animate-spin" aria-hidden="true" />
            ) : (
              <Sparkle aria-hidden="true" />
            )}
            {t('translations.translateAI')}
          </Button>
        )}
        <Button variant="ghost" size="sm" onClick={onCancel} disabled={saving}>
          {t('actions.cancel')}
        </Button>
        <Button
          size="sm"
          onClick={() => void save()}
          disabled={saving || translating}
        >
          {saving ? t('actions.saving') : t('actions.save')}
        </Button>
      </div>
    </div>
  );
}
