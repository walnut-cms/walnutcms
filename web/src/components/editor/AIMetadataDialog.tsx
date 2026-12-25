import { Check, Sparkle, Spinner } from '@phosphor-icons/react';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import {
  type AIGenerateRequest,
  type AIGenerateResponse,
  type AIOperation,
  adminUrl,
  api,
} from '@/lib/api';
import { sentenceCase } from '@/lib/format';
import { cn, errorMessage } from '@/lib/utils';

type AIMetadataDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  siteId: string;
  typeKey: string;
  entryId: string;
  documentState: Record<string, unknown>;
  taxonomyTermIds: Record<string, string[]>;
  titleFieldKey?: string;
  excerptFieldKey?: string;
  metaDescFieldKey?: string;
  contentFieldKey?: string;
  onApplyFieldValues: (
    values: Record<string, unknown>,
    slugValue?: string,
  ) => void;
  onApplyTaxonomies: (taxonomyTermIds: Record<string, string[]>) => void;
  onApplyOutline: (outline: AIGenerateResponse['outline']) => void;
  onApplyDraft: (draft: NonNullable<AIGenerateResponse['draft']>) => void;
  hasContentField: boolean;
};

type MetadataOperation = Extract<
  AIOperation,
  'metadata' | 'seo' | 'slug' | 'outline' | 'draft_from_brief'
>;

const OPERATION_TABS: { value: MetadataOperation }[] = [
  { value: 'metadata' },
  { value: 'seo' },
  { value: 'slug' },
  { value: 'outline' },
  { value: 'draft_from_brief' },
];

function inferFieldKey(
  label: string,
  options: {
    titleFieldKey?: string;
    excerptFieldKey?: string;
    metaDescFieldKey?: string;
  },
) {
  const normalized = label.trim().toLowerCase();
  if (normalized.includes('meta description')) return options.metaDescFieldKey;
  if (normalized.includes('excerpt') || normalized.includes('summary'))
    return options.excerptFieldKey;
  if (normalized.includes('slug')) return 'slug';
  if (normalized.includes('title') || normalized.includes('headline'))
    return options.titleFieldKey;
  return undefined;
}

function humanizeFieldKey(key: string): string {
  return sentenceCase(key);
}

export function AIMetadataDialog({
  open,
  onOpenChange,
  siteId,
  typeKey,
  entryId,
  documentState,
  taxonomyTermIds,
  titleFieldKey,
  excerptFieldKey,
  metaDescFieldKey,
  onApplyFieldValues,
  onApplyTaxonomies,
  onApplyOutline,
  onApplyDraft,
}: AIMetadataDialogProps) {
  const { t } = useTranslation(['ai', 'common']);
  const [operation, setOperation] = useState<MetadataOperation>('metadata');
  const [brief, setBrief] = useState('');
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<AIGenerateResponse | null>(null);
  const [selectedFields, setSelectedFields] = useState<Record<string, string>>(
    {},
  );
  const [includeTaxonomies, setIncludeTaxonomies] = useState(false);

  const handleGenerate = async () => {
    setLoading(true);
    setResult(null);
    setSelectedFields({});
    setIncludeTaxonomies(false);
    try {
      const response = await api.post<AIGenerateResponse>(
        adminUrl(siteId, '/ai/generate'),
        {
          type_key: typeKey,
          entry_id: entryId,
          operation,
          document: documentState,
          taxonomy_term_ids: taxonomyTermIds,
          brief,
          candidate_count: 3,
        } satisfies AIGenerateRequest,
      );
      setResult(response);

      const autoSelections: Record<string, string> = {};
      if (response.fields) {
        for (const [key, value] of Object.entries(response.fields)) {
          const firstValue = Array.isArray(value) ? value[0] : value;
          if (
            firstValue !== undefined &&
            firstValue !== null &&
            String(firstValue).trim()
          ) {
            autoSelections[key] = String(firstValue);
          }
        }
      }
      for (const suggestion of response.suggestions) {
        const fieldKey = inferFieldKey(suggestion.label, {
          titleFieldKey,
          excerptFieldKey,
          metaDescFieldKey,
        });
        if (fieldKey && !autoSelections[fieldKey]) {
          autoSelections[fieldKey] = suggestion.text;
        }
      }
      setSelectedFields(autoSelections);
      if (Object.keys(response.taxonomy_term_ids || {}).length > 0) {
        setIncludeTaxonomies(true);
      }
    } catch (error) {
      toast.error(errorMessage(error, t('metadata.generateFailed')));
    } finally {
      setLoading(false);
    }
  };

  const handleApply = () => {
    if (!result) return;

    if (operation === 'outline' && result.outline.length > 0) {
      onApplyOutline(result.outline);
      onOpenChange(false);
      return;
    }

    if (operation === 'draft_from_brief' && result.draft?.blocks?.length) {
      onApplyDraft(result.draft);
      onOpenChange(false);
      return;
    }

    const fieldValues: Record<string, unknown> = {};
    let slugValue: string | undefined;

    for (const [key, value] of Object.entries(selectedFields)) {
      if (key === 'slug') {
        slugValue = value;
      } else {
        fieldValues[key] = value;
      }
    }

    if (Object.keys(fieldValues).length > 0 || slugValue) {
      onApplyFieldValues(fieldValues, slugValue);
    }

    if (includeTaxonomies && result.taxonomy_term_ids) {
      onApplyTaxonomies(result.taxonomy_term_ids);
    }

    onOpenChange(false);
  };

  const toggleFieldSelection = (fieldKey: string, value: string) => {
    setSelectedFields((current) => {
      if (current[fieldKey] === value) {
        const next = { ...current };
        delete next[fieldKey];
        return next;
      }
      return { ...current, [fieldKey]: value };
    });
  };

  const selectedCount =
    Object.keys(selectedFields).length + (includeTaxonomies ? 1 : 0);

  const fieldResults = useMemo(() => {
    if (!result) return [];

    const items: {
      fieldKey: string;
      fieldLabel: string;
      values: string[];
    }[] = [];

    if (result.fields) {
      for (const [key, value] of Object.entries(result.fields)) {
        const values: string[] = [];
        const seenValues = new Set<string>();
        for (const candidate of Array.isArray(value) ? value : [value]) {
          if (candidate === undefined || candidate === null) continue;
          const normalizedValue = String(candidate);
          if (!normalizedValue.trim() || seenValues.has(normalizedValue))
            continue;
          seenValues.add(normalizedValue);
          values.push(normalizedValue);
        }
        if (values.length > 0) {
          items.push({
            fieldKey: key,
            fieldLabel: humanizeFieldKey(key),
            values,
          });
        }
      }
    }

    if (operation === 'metadata' || operation === 'seo') {
      for (const suggestion of result.suggestions) {
        const fk = inferFieldKey(suggestion.label, {
          titleFieldKey,
          excerptFieldKey,
          metaDescFieldKey,
        });
        if (fk) {
          const existing = items.find((i) => i.fieldKey === fk);
          if (existing) {
            if (!existing.values.includes(suggestion.text)) {
              existing.values.push(suggestion.text);
            }
          } else {
            items.push({
              fieldKey: fk,
              fieldLabel: humanizeFieldKey(fk),
              values: [suggestion.text],
            });
          }
        }
      }
    }

    return items;
  }, [result, operation, titleFieldKey, excerptFieldKey, metaDescFieldKey]);

  const hasTaxonomies =
    result && Object.keys(result.taxonomy_term_ids || {}).length > 0;
  const hasOutline = result && result.outline.length > 0;
  const hasDraft = result && result.draft?.blocks?.length;
  const hasResults =
    fieldResults.length > 0 || hasTaxonomies || hasOutline || hasDraft;

  const canApply =
    hasResults &&
    (operation === 'outline' ||
      operation === 'draft_from_brief' ||
      selectedCount > 0);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="w-[min(92vw,720px)] max-w-none gap-0"
        aria-describedby={undefined}
      >
        <DialogHeader className="pb-4">
          <DialogTitle className="flex items-center gap-2">
            <Sparkle className="h-4 w-4 text-primary" />
            {t('metadata.title')}
          </DialogTitle>
        </DialogHeader>

        <div className="flex gap-1 rounded-lg bg-muted/50 p-1 mb-4">
          {OPERATION_TABS.map((tab) => (
            <button
              key={tab.value}
              type="button"
              className={cn(
                'flex-1 rounded-md px-3 py-1.5 text-xs font-medium transition-colors',
                operation === tab.value
                  ? 'border border-border bg-card text-foreground'
                  : 'text-muted-foreground hover:text-foreground',
              )}
              onClick={() => {
                setOperation(tab.value);
                setResult(null);
                setSelectedFields({});
                setIncludeTaxonomies(false);
              }}
            >
              {t(`metadata.operations.${tab.value}`)}
            </button>
          ))}
        </div>

        {(operation === 'outline' || operation === 'draft_from_brief') && (
          <div className="mb-4 space-y-2">
            <Label htmlFor="ai-brief" className="text-xs">
              {t('metadata.brief')}
            </Label>
            <Textarea
              id="ai-brief"
              value={brief}
              onChange={(event) => setBrief(event.target.value)}
              rows={3}
              placeholder={t('metadata.briefPlaceholder')}
              className="text-sm"
            />
          </div>
        )}

        <Button
          onClick={handleGenerate}
          disabled={loading}
          className="mb-4 w-full"
          size="sm"
        >
          {loading ? (
            <>
              <Spinner className="h-4 w-4 animate-spin" />
              {t('field.generating')}
            </>
          ) : result ? (
            <>
              <Sparkle className="h-4 w-4" />
              {t('field.regenerate')}
            </>
          ) : (
            t('field.generate')
          )}
        </Button>

        {result && hasResults && (
          <div className="max-h-[50vh] overflow-y-auto overscroll-contain -mx-6 px-6">
            {fieldResults.length > 0 && (
              <div className="space-y-4 mb-4">
                {fieldResults.map(({ fieldKey, fieldLabel, values }) => (
                  <div key={fieldKey}>
                    <div className="mb-2 text-xs font-medium text-muted-foreground">
                      {fieldLabel}
                    </div>
                    <div className="space-y-1">
                      {values.map((value) => {
                        const isSelected = selectedFields[fieldKey] === value;
                        return (
                          <button
                            key={`${fieldKey}-${value}`}
                            type="button"
                            className={cn(
                              'flex w-full items-start gap-3 rounded-lg border border-transparent px-3 py-2.5 text-left transition-colors',
                              isSelected
                                ? 'border-primary/30 bg-primary/8'
                                : 'hover:bg-accent/50',
                            )}
                            onClick={() =>
                              toggleFieldSelection(fieldKey, value)
                            }
                            aria-label={t('metadata.selectValue', {
                              field: fieldLabel,
                              value,
                            })}
                          >
                            <div
                              className={cn(
                                'mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border transition-colors',
                                isSelected
                                  ? 'border-primary bg-primary'
                                  : 'border-muted-foreground/40',
                              )}
                            >
                              {isSelected && (
                                <Check className="h-2.5 w-2.5 text-primary-foreground" />
                              )}
                            </div>
                            <p className="min-w-0 flex-1 whitespace-pre-wrap text-sm leading-relaxed text-foreground">
                              {value}
                            </p>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
            )}

            {hasTaxonomies && (
              <div className="mb-4">
                <button
                  type="button"
                  className={cn(
                    'flex w-full items-start gap-3 rounded-lg border border-transparent px-3 py-2.5 text-left transition-colors',
                    includeTaxonomies
                      ? 'border-primary/30 bg-primary/8'
                      : 'hover:bg-accent/50',
                  )}
                  onClick={() => setIncludeTaxonomies(!includeTaxonomies)}
                >
                  <div
                    className={cn(
                      'mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border transition-colors',
                      includeTaxonomies
                        ? 'border-primary bg-primary'
                        : 'border-muted-foreground/40',
                    )}
                  >
                    {includeTaxonomies && (
                      <Check className="h-2.5 w-2.5 text-primary-foreground" />
                    )}
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="mb-1 text-xs font-medium text-muted-foreground">
                      {t('metadata.taxonomySuggestions')}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {Object.entries(result.taxonomy_term_ids).map(
                        ([taxonomyKey, termIds]) => (
                          <span
                            key={taxonomyKey}
                            className="inline-flex items-center rounded-md bg-secondary px-2 py-0.5 text-xs font-medium text-secondary-foreground"
                          >
                            {t('metadata.taxonomyTerms', {
                              taxonomy: taxonomyKey,
                              count: termIds.length,
                            })}
                          </span>
                        ),
                      )}
                    </div>
                  </div>
                </button>
              </div>
            )}

            {hasOutline && operation === 'outline' && (
              <div className="mb-4 space-y-3">
                <div className="text-xs font-medium text-muted-foreground">
                  {t('metadata.generatedOutline')}
                </div>
                <div className="space-y-3 text-sm">
                  {result.outline.map((section, sectionIndex) => (
                    <div
                      key={`${sectionIndex}:${section.heading}:${section.bullets.join('\u001f')}`}
                    >
                      <div className="font-medium text-foreground">
                        {section.heading}
                      </div>
                      <ul className="mt-1 space-y-0.5 text-muted-foreground">
                        {section.bullets.map((bullet, bulletIndex) => (
                          <li key={bulletIndex} className="flex gap-2">
                            <span className="text-muted-foreground">•</span>
                            {bullet}
                          </li>
                        ))}
                      </ul>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {hasDraft && operation === 'draft_from_brief' && (
              <div className="mb-4 space-y-3">
                <div className="text-xs font-medium text-muted-foreground">
                  {t('metadata.generatedDraft')}
                </div>
                <div className="space-y-2 text-sm text-foreground">
                  {result.draft.blocks?.map((block, index) => (
                    <p
                      key={`${block.type}-${index}`}
                      className="leading-relaxed"
                    >
                      {block.text || block.items?.join(', ')}
                    </p>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}

        {result && !hasResults && !loading && (
          <div className="py-6 text-center">
            <p className="text-sm text-muted-foreground">
              {t('metadata.noResults')}
            </p>
          </div>
        )}

        <DialogFooter className="mt-4">
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common:actions.cancel')}
          </Button>
          {result && canApply && (
            <Button onClick={handleApply}>
              {operation === 'outline'
                ? t('metadata.applyOutline')
                : operation === 'draft_from_brief'
                  ? t('metadata.applyDraft')
                  : selectedCount > 0
                    ? t('metadata.applyCount', { count: selectedCount })
                    : t('common:actions.apply')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
