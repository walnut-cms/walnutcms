import {
  ArrowsInSimple,
  ArrowsOutSimple,
  Check,
  Checks,
  type Icon,
  Pencil,
  Sparkle,
  SpeakerHigh,
  Spinner,
  TextAa,
  X,
} from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  type AIGenerateRequest,
  type AIGenerateResponse,
  type AIOperation,
  type AISuggestion,
  adminUrl,
  api,
} from '@/lib/api';
import { cn, errorMessage } from '@/lib/utils';
import { richTextToPlainText } from './document';

type AIFieldPanelProps = {
  siteId: string;
  typeKey: string;
  entryId: string;
  fieldKey: string;
  fieldLabel: string;
  fieldType: string;
  documentState: Record<string, unknown>;
  taxonomyTermIds: Record<string, string[]>;
  defaultOperation?: AIOperation;
  onApply: (text: string) => void;
  onClose: () => void;
};

type AIOperationTone = 'info' | 'success' | 'violet' | 'warning';

const operationToneStyles: Record<
  AIOperationTone,
  { icon: string; selected: string }
> = {
  info: {
    icon: 'text-info',
    selected: 'border-info-solid/35 bg-info-solid/[0.1]',
  },
  success: {
    icon: 'text-success',
    selected: 'border-success-solid/35 bg-success-solid/[0.1]',
  },
  violet: {
    icon: 'text-violet',
    selected: 'border-violet/35 bg-violet/[0.1]',
  },
  warning: {
    icon: 'text-warning',
    selected: 'border-warning-solid/35 bg-warning-solid/[0.1]',
  },
};

const FIELD_OPERATIONS: {
  value: Extract<
    AIOperation,
    'rewrite' | 'expand' | 'shorten' | 'grammar' | 'tone' | 'title_suggestions'
  >;
  icon: Icon;
  tone: AIOperationTone;
}[] = [
  { value: 'rewrite', icon: Pencil, tone: 'violet' },
  { value: 'expand', icon: ArrowsOutSimple, tone: 'info' },
  { value: 'shorten', icon: ArrowsInSimple, tone: 'warning' },
  { value: 'grammar', icon: Checks, tone: 'success' },
  { value: 'tone', icon: SpeakerHigh, tone: 'violet' },
  { value: 'title_suggestions', icon: TextAa, tone: 'info' },
];

export function AIFieldPanel({
  siteId,
  typeKey,
  entryId,
  fieldKey,
  fieldLabel,
  fieldType,
  documentState,
  taxonomyTermIds,
  defaultOperation = 'rewrite',
  onApply,
  onClose,
}: AIFieldPanelProps) {
  const { t } = useTranslation(['ai', 'common']);
  const [operation, setOperation] = useState<AIOperation>(defaultOperation);
  const [tone, setTone] = useState<'professional' | 'casual' | 'urgent'>(
    'professional',
  );
  const [loading, setLoading] = useState(false);
  const [results, setResults] = useState<AISuggestion[]>([]);
  const [hasGenerated, setHasGenerated] = useState(false);
  const [resultsDialogOpen, setResultsDialogOpen] = useState(false);
  const useResultsDialog = fieldType === 'rich_text';

  const handleGenerate = async () => {
    setLoading(true);
    setResults([]);
    try {
      const selectedValue = documentState[fieldKey];
      const selectedText =
        fieldType === 'rich_text'
          ? richTextToPlainText(selectedValue).trim()
          : typeof selectedValue === 'string'
            ? selectedValue
            : '';

      const result = await api.post<AIGenerateResponse>(
        adminUrl(siteId, '/ai/generate'),
        {
          type_key: typeKey,
          entry_id: entryId,
          operation,
          field_key: fieldKey,
          selected_text: selectedText,
          document: documentState,
          taxonomy_term_ids: taxonomyTermIds,
          tone,
          candidate_count: 3,
        } satisfies AIGenerateRequest,
      );
      const suggestions = result.suggestions || [];
      setResults(suggestions);
      setHasGenerated(true);
      if (useResultsDialog && suggestions.length > 0) {
        setResultsDialogOpen(true);
      }
    } catch (error) {
      toast.error(errorMessage(error, t('field.generateFailed')));
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="mt-2 overflow-hidden rounded-lg border border-violet/25 bg-muted/30">
      <div className="flex items-center justify-between gap-2 border-b border-border/50 px-3 py-2">
        <div className="flex items-center gap-2">
          <Sparkle className="h-3.5 w-3.5 text-violet" />
          <span className="text-xs font-medium text-foreground">
            {t('field.title', { field: fieldLabel })}
          </span>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="h-6 w-6"
          onClick={onClose}
          aria-label={t('field.close')}
        >
          <X className="h-3.5 w-3.5" />
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-1.5 px-3 pt-2.5 pb-2">
        {FIELD_OPERATIONS.map((op) => {
          const Icon = op.icon;
          const isActive = operation === op.value;
          const tone = operationToneStyles[op.tone];
          return (
            <button
              key={op.value}
              type="button"
              className={cn(
                'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium text-foreground transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/35',
                isActive
                  ? tone.selected
                  : 'border-transparent bg-secondary hover:border-border-strong hover:bg-accent',
              )}
              onClick={() => {
                setOperation(op.value);
                setResults([]);
                setHasGenerated(false);
              }}
            >
              <Icon className={cn('h-3 w-3', tone.icon)} />
              {t(`field.operations.${op.value}`)}
            </button>
          );
        })}
      </div>

      {operation === 'tone' && (
        <div className="flex items-center gap-2 px-3 pb-2">
          <span className="text-xs text-muted-foreground">
            {t('field.toneLabel')}
          </span>
          <Select
            value={tone}
            onValueChange={(value) =>
              setTone(value as 'professional' | 'casual' | 'urgent')
            }
          >
            <SelectTrigger className="h-7 w-32 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="professional">
                {t('field.tones.professional')}
              </SelectItem>
              <SelectItem value="casual">{t('field.tones.casual')}</SelectItem>
              <SelectItem value="urgent">{t('field.tones.urgent')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
      )}

      <div className="px-3 pb-2.5">
        <Button
          type="button"
          size="sm"
          className="h-8 w-full text-xs"
          onClick={handleGenerate}
          disabled={loading}
        >
          {loading ? (
            <>
              <Spinner className="h-3.5 w-3.5 animate-spin" />
              {t('field.generating')}
            </>
          ) : hasGenerated ? (
            <>
              <Sparkle className="h-3.5 w-3.5" />
              {t('field.regenerate')}
            </>
          ) : (
            <>
              <Sparkle className="h-3.5 w-3.5" />
              {t('field.generate')}
            </>
          )}
        </Button>
      </div>

      {!useResultsDialog && results.length > 0 && (
        <div className="border-t border-border/50">
          <div className="px-3 pt-2.5 pb-1">
            <span className="text-xs font-medium text-muted-foreground">
              {t('field.results', { count: results.length })}
            </span>
          </div>
          <div className="max-h-64 space-y-1 overflow-y-auto overscroll-contain px-3 pb-3">
            {results.map((suggestion) => (
              <button
                key={suggestion.id}
                type="button"
                className="group flex w-full items-start gap-3 rounded-md px-3 py-2.5 text-left transition-colors hover:bg-accent/50"
                onClick={() => onApply(suggestion.text)}
                aria-label={t('field.applyLabel', {
                  text: suggestion.text.slice(0, 60),
                })}
              >
                <div className="min-w-0 flex-1">
                  <p className="text-xs font-medium text-muted-foreground mb-0.5">
                    {suggestion.label}
                  </p>
                  <p className="whitespace-pre-wrap text-sm leading-relaxed text-foreground">
                    {suggestion.text}
                  </p>
                </div>
                <div className="flex shrink-0 items-center gap-1 rounded-md bg-primary/10 px-2 py-1 text-xs font-medium text-primary opacity-0 transition-opacity group-hover:opacity-100">
                  <Check className="h-3 w-3" />
                  {t('common:actions.apply')}
                </div>
              </button>
            ))}
          </div>
        </div>
      )}

      {useResultsDialog && results.length > 0 && !resultsDialogOpen && (
        <div className="border-t border-border/50 px-3 py-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-7 w-full text-xs"
            onClick={() => setResultsDialogOpen(true)}
          >
            {t('field.viewSuggestions', { count: results.length })}
          </Button>
        </div>
      )}

      {hasGenerated && results.length === 0 && !loading && (
        <div className="border-t border-border/50 px-3 py-4 text-center">
          <p className="text-xs text-muted-foreground">
            {t('field.noSuggestions')}
          </p>
        </div>
      )}

      {useResultsDialog && (
        <Dialog open={resultsDialogOpen} onOpenChange={setResultsDialogOpen}>
          <DialogContent className="flex max-h-[85vh] flex-col gap-0 p-0 sm:max-w-3xl lg:max-w-4xl">
            <DialogHeader className="border-b border-border/50 px-5 py-4">
              <DialogTitle className="flex items-center gap-2 text-base">
                <Sparkle className="h-4 w-4 text-primary" />
                {t('field.suggestionsTitle', { field: fieldLabel })}
              </DialogTitle>
              <p className="text-xs text-muted-foreground">
                {t('field.suggestionsHint', { count: results.length })}
              </p>
            </DialogHeader>
            <div className="flex-1 space-y-3 overflow-y-auto overscroll-contain px-5 py-4">
              {results.map((suggestion) => (
                <button
                  key={suggestion.id}
                  type="button"
                  className="group flex w-full items-start gap-3 rounded-lg border border-border/60 bg-card px-4 py-3 text-left transition-colors hover:border-primary/40 hover:bg-accent/40"
                  onClick={() => {
                    onApply(suggestion.text);
                    setResultsDialogOpen(false);
                  }}
                  aria-label={t('field.applyLabel', {
                    text: suggestion.text.slice(0, 60),
                  })}
                >
                  <div className="min-w-0 flex-1">
                    <p className="mb-1 text-xs font-medium text-muted-foreground">
                      {suggestion.label}
                    </p>
                    <p className="whitespace-pre-wrap text-sm leading-relaxed text-foreground">
                      {suggestion.text}
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-1 rounded-md bg-primary/10 px-2.5 py-1.5 text-xs font-medium text-primary opacity-0 transition-opacity group-hover:opacity-100">
                    <Check className="h-3.5 w-3.5" />
                    {t('common:actions.apply')}
                  </div>
                </button>
              ))}
            </div>
            <div className="flex items-center justify-between border-t border-border/50 px-5 py-3">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setResultsDialogOpen(false)}
              >
                {t('common:actions.close')}
              </Button>
              <Button
                type="button"
                size="sm"
                onClick={handleGenerate}
                disabled={loading}
              >
                {loading ? (
                  <>
                    <Spinner className="h-3.5 w-3.5 animate-spin" />
                    {t('field.generating')}
                  </>
                ) : (
                  <>
                    <Sparkle className="h-3.5 w-3.5" />
                    {t('field.regenerate')}
                  </>
                )}
              </Button>
            </div>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
