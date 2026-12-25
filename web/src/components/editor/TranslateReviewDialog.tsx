import { ArrowsClockwise, Sparkle, Spinner } from '@phosphor-icons/react';
import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { failureFieldKey, useAITranslation } from '@/hooks/useAITranslation';
import {
  type AITranslateResponse,
  adminUrl,
  api,
  type ContentEntryDetail,
  type ContentField,
  type EntryTranslation,
  type SiteLocale,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';
import { errorMessage } from '@/lib/utils';
import { fieldValueToText } from './document';
import { entryHeadDocument, localeName } from './translation';

type TranslateReviewDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  siteId: string;
  typeKey: string;
  fields: ContentField[];
  locales: SiteLocale[];
  /** Language of the entry being edited, which receives the text. */
  targetLocale: string;
  /** Translations the text can come from: the group without this entry. */
  sources: EntryTranslation[];
  defaultSourceEntryId?: string;
  /** The editor's current values, shown beside the new ones. */
  documentState: Record<string, unknown>;
  onApply: (values: Record<string, unknown>) => void;
};

/**
 * Translates another language's version of the entry with AI and lets the
 * editor apply it field by field, keeping the fields they want as they are.
 * Nothing is saved until the editor saves the draft.
 */
export function TranslateReviewDialog({
  open,
  onOpenChange,
  ...review
}: TranslateReviewDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-3xl">
        <TranslateReview {...review} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

/** Mounted while the dialog is open, so each opening starts over. */
function TranslateReview({
  onClose,
  siteId,
  typeKey,
  fields,
  locales,
  targetLocale,
  sources,
  defaultSourceEntryId,
  documentState,
  onApply,
}: Omit<TranslateReviewDialogProps, 'open' | 'onOpenChange'> & {
  onClose: () => void;
}) {
  const { t } = useTranslation(['content', 'common']);
  const queryClient = useQueryClient();
  const [sourceId, setSourceId] = useState(
    defaultSourceEntryId ?? sources[0]?.entry_id ?? '',
  );
  const source = sources.find((item) => item.entry_id === sourceId);
  const [sourceDocument, setSourceDocument] = useState<Record<
    string,
    unknown
  > | null>(null);
  const [loadingSource, setLoadingSource] = useState(false);
  const [sourceError, setSourceError] = useState<unknown>(null);
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const translation = useAITranslation({
    siteId,
    typeKey,
    sourceLocale: source?.locale ?? '',
    targetLocale,
  });
  const { reset } = translation;

  const startOver = (nextSourceId: string) => {
    setSourceId(nextSourceId);
    setSourceDocument(null);
    setSourceError(null);
    setSelected(new Set());
    reset();
  };

  const run = async () => {
    if (!source) return;
    startOver(sourceId);
    setLoadingSource(true);
    let document: Record<string, unknown>;
    try {
      const detail = await queryClient.fetchQuery({
        queryKey: queryKeys.contentEntry(siteId, typeKey, source.entry_id),
        queryFn: () =>
          api.get<ContentEntryDetail>(
            adminUrl(siteId, `/content/${typeKey}/${source.entry_id}`),
          ),
      });
      document = entryHeadDocument(detail);
    } catch (error) {
      setSourceError(error);
      return;
    } finally {
      setLoadingSource(false);
    }
    setSourceDocument(document);
    // useAITranslation reports its own failure.
    const result = await translation.translate(document);
    if (result) setSelected(new Set(completeFields(result)));
  };

  const retry = async (fieldKey: string) => {
    if (!sourceDocument) return;
    const result = await translation.translate(sourceDocument, [fieldKey]);
    if (result && completeFields(result).includes(fieldKey)) {
      setSelected((current) => new Set(current).add(fieldKey));
    }
  };

  const failedByField = new Map<string, string[]>();
  for (const failure of translation.failed) {
    const key = failureFieldKey(failure.path);
    failedByField.set(key, [
      ...(failedByField.get(key) ?? []),
      t(`translate.reasons.${failure.reason}`),
    ]);
  }
  const isTranslated = (key: string) => Object.hasOwn(translation.fields, key);
  const resultFields = fields.filter(
    (field) => isTranslated(field.key) || failedByField.has(field.key),
  );
  const translating = loadingSource || translation.status === 'translating';
  const applicable = [...selected].filter(isTranslated);

  const apply = () => {
    onApply(
      Object.fromEntries(
        applicable.map((key) => [key, translation.fields[key]]),
      ),
    );
    onClose();
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>{t('translate.reviewTitle')}</DialogTitle>
        <DialogDescription>
          {t('translate.reviewDescription', {
            target: localeName(locales, targetLocale),
          })}
        </DialogDescription>
      </DialogHeader>

      <div className="flex flex-wrap items-end gap-3">
        <Field
          id="translate-source"
          label={t('translate.source')}
          className="min-w-48 flex-1"
        >
          <Select
            value={sourceId}
            onValueChange={startOver}
            disabled={translating}
          >
            <SelectTrigger id="translate-source" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {sources.map((item) => (
                <SelectItem key={item.entry_id} value={item.entry_id}>
                  {localeName(locales, item.locale)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Button onClick={() => void run()} disabled={!source || translating}>
          {translating ? (
            <Spinner className="animate-spin" aria-hidden="true" />
          ) : (
            <Sparkle aria-hidden="true" />
          )}
          {translating
            ? t('translate.translating')
            : translation.status === 'idle'
              ? t('translate.run')
              : t('translate.runAgain')}
        </Button>
      </div>

      {sourceError !== null && (
        <Notice tone="danger">
          {errorMessage(sourceError, t('translate.sourceFailed'))}
        </Notice>
      )}
      {translation.status === 'error' && (
        <Notice tone="danger">
          {errorMessage(translation.error, t('translate.failed'))}
        </Notice>
      )}

      {resultFields.length > 0 && (
        <ul className="max-h-[50vh] divide-y divide-border overflow-y-auto rounded-lg border border-border">
          {resultFields.map((field) => {
            const id = `translate-apply-${field.key}`;
            const failures = failedByField.get(field.key);
            const translated = isTranslated(field.key);
            return (
              <li key={field.key} className="space-y-2 p-3">
                <div className="flex items-center gap-2.5">
                  <Checkbox
                    id={id}
                    checked={translated && selected.has(field.key)}
                    disabled={!translated || translating}
                    onCheckedChange={(checked) =>
                      setSelected((current) => {
                        const next = new Set(current);
                        if (checked === true) next.add(field.key);
                        else next.delete(field.key);
                        return next;
                      })
                    }
                  />
                  <Label htmlFor={id} className="flex-1">
                    {field.label}
                  </Label>
                  {failures && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => void retry(field.key)}
                      disabled={translating}
                    >
                      <ArrowsClockwise aria-hidden="true" />
                      {t('common:actions.retry')}
                    </Button>
                  )}
                </div>
                {failures && (
                  <p className="pl-6.5 text-xs text-destructive">
                    {failures.join(' ')}
                  </p>
                )}
                <div className="grid gap-2 pl-6.5 sm:grid-cols-2">
                  <ReviewValue
                    label={t('translate.current')}
                    value={documentState[field.key]}
                    muted
                  />
                  <ReviewValue
                    label={t('translate.translated')}
                    value={
                      translated
                        ? translation.fields[field.key]
                        : t('translate.notTranslated')
                    }
                    muted={!translated}
                  />
                </div>
              </li>
            );
          })}
        </ul>
      )}

      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t('common:actions.cancel')}
        </Button>
        <Button
          onClick={apply}
          disabled={applicable.length === 0 || translating}
        >
          {t('translate.applySelected', { count: applicable.length })}
        </Button>
      </DialogFooter>
    </>
  );
}

/** The fields translated in full; a failed part keeps its source text. */
function completeFields(result: AITranslateResponse) {
  const failed = new Set(
    result.failed_fields.map((failure) => failureFieldKey(failure.path)),
  );
  return Object.keys(result.fields).filter((key) => !failed.has(key));
}

function ReviewValue({
  label,
  value,
  muted = false,
}: {
  label: string;
  value: unknown;
  muted?: boolean;
}) {
  const text = fieldValueToText(value);
  return (
    <div className="min-w-0 space-y-1">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p
        className={
          muted
            ? 'line-clamp-6 whitespace-pre-wrap break-words text-sm text-muted-foreground'
            : 'line-clamp-6 whitespace-pre-wrap break-words text-sm'
        }
      >
        {text || '—'}
      </p>
    </div>
  );
}
