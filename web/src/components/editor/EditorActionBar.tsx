import { Check, FloppyDisk, SidebarSimple } from '@phosphor-icons/react';
import { memo, type ReactNode, type Ref } from 'react';
import { useTranslation } from 'react-i18next';
import { AIAssistButton } from '@/components/editor/AIAssistButton';
import { primaryTransitionKey } from '@/components/editor/transitionPresentation';
import { WorkflowActions } from '@/components/editor/WorkflowActions';
import { Button } from '@/components/ui/button';
import { ContentStageBadge } from '@/components/ui/content-stage-badge';
import { BackLink } from '@/components/ui/page';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { useCompactLayout } from '@/hooks/useCompactLayout';
import { type WorkflowTransition } from '@/lib/api';
import { contentStagePresentation } from '@/lib/contentStatus';
import { formatClock, formatDayMonth, isToday } from '@/lib/format';
import { formatShortcut } from '@/lib/shortcuts';
import { cn } from '@/lib/utils';

function SaveStatus({
  hasUnsavedChanges,
  savedAt,
}: {
  hasUnsavedChanges: boolean;
  savedAt?: string;
}) {
  const { t } = useTranslation('content');
  if (hasUnsavedChanges) {
    return (
      <span
        role="status"
        className="mr-1 inline-flex items-center gap-1.5 text-xs text-muted-foreground"
      >
        <span
          className="size-1.5 rounded-full bg-warning-solid"
          aria-hidden="true"
        />
        {t('editor.unsaved')}
      </span>
    );
  }
  if (!savedAt) return null;
  const date = new Date(savedAt);
  return (
    <span
      role="status"
      className="mr-1 inline-flex items-center gap-1.5 text-xs text-muted-foreground"
    >
      <Check className="size-3.5 text-success" aria-hidden="true" />
      {isToday(date)
        ? t('editor.savedAt', { time: formatClock(date) })
        : t('editor.savedOn', { date: formatDayMonth(date) })}
    </span>
  );
}

type EditorActionBarProps = {
  ref?: Ref<HTMLDivElement>;
  backTo: string;
  backLabel: string;
  onBack: () => void;
  title: string;
  stageKey: string;
  /** Unsaved edits to the document; they block workflow steps. */
  isDirty: boolean;
  /** Unsaved edits of any kind, including the schedule. */
  hasUnsavedChanges: boolean;
  savedAt?: string;
  readOnly: boolean;
  onAIAssist?: () => void;
  onSave: () => void;
  transitions: WorkflowTransition[];
  onTransition: (transition: WorkflowTransition) => void;
  settingsOpen: boolean;
  onToggleSettings: () => void;
  /** The language switcher, on translatable types. Keep it memoized. */
  localeSwitcher?: ReactNode;
  /** The Preview button, beside Save. Keep it memoized. */
  preview?: ReactNode;
};

/**
 * The content editor's sticky action bar: where the entry sits, whether it is
 * saved, and the actions that save it or move it through the workflow.
 *
 * Memoized, so pass stable callbacks: the editor re-renders on every
 * keystroke, and none of that typing changes the bar until the draft first
 * becomes dirty.
 */
export const EditorActionBar = memo(function EditorActionBar({
  ref,
  backTo,
  backLabel,
  onBack,
  title,
  stageKey,
  isDirty,
  hasUnsavedChanges,
  savedAt,
  readOnly,
  onAIAssist,
  onSave,
  transitions,
  onTransition,
  settingsOpen,
  onToggleSettings,
  localeSwitcher,
  preview,
}: EditorActionBarProps) {
  const { t } = useTranslation('content');
  const mainKey = primaryTransitionKey(transitions);
  // Unsaved edits make saving the next step; otherwise the workflow's next
  // step is. Either way exactly one button in the bar is primary.
  const workflowIsNextStep = !isDirty && Boolean(mainKey);

  // Below the desktop breakpoint the bar keeps only navigation and the main
  // actions; the stage, locale and secondary actions move to a row beneath.
  const compact = useCompactLayout();
  const stageBadge = (
    <ContentStageBadge
      stage={contentStagePresentation(stageKey)}
      className="shrink-0"
    />
  );
  const secondaryActions = (
    <>
      <SaveStatus hasUnsavedChanges={hasUnsavedChanges} savedAt={savedAt} />
      {preview}
      {onAIAssist && !readOnly && (
        <AIAssistButton
          label={t('editor.aiAssist')}
          size="icon"
          onClick={onAIAssist}
        />
      )}
    </>
  );
  return (
    <>
      <div
        ref={ref}
        className={cn(
          'sticky top-0 z-20 border-b border-border bg-background/95 px-2 backdrop-blur-sm sm:px-5',
          compact ? 'py-2' : 'py-2.5',
        )}
      >
        <div
          className={cn(
            'flex items-center',
            compact ? 'gap-1' : 'flex-wrap gap-x-3 gap-y-2',
          )}
        >
          <div
            className={cn(
              'flex min-w-0 flex-1 items-center gap-2',
              !compact && 'basis-60',
            )}
          >
            <BackLink
              to={backTo}
              className={cn('shrink-0', compact && 'size-10 justify-center')}
              onClick={(event) => {
                event.preventDefault();
                onBack();
              }}
            >
              <span className={compact ? 'sr-only' : undefined}>
                {backLabel}
              </span>
            </BackLink>
            {!compact && (
              <span
                className="text-sm text-muted-foreground"
                aria-hidden="true"
              >
                /
              </span>
            )}
            <h1 className="min-w-0 truncate text-sm font-normal text-foreground max-sm:sr-only">
              {title}
            </h1>
            {!compact && (
              <>
                {stageBadge}
                {localeSwitcher}
              </>
            )}
          </div>
          <div
            className={cn(
              'flex items-center',
              compact ? 'gap-1' : 'flex-wrap gap-2',
            )}
          >
            {!compact && secondaryActions}
            {!readOnly && (
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    variant={workflowIsNextStep ? 'ghost' : 'neutral'}
                    onClick={onSave}
                    className="max-[360px]:size-10 max-[360px]:px-0"
                  >
                    <FloppyDisk className="min-[360px]:hidden" />
                    <span className="max-[360px]:sr-only">
                      {t('editor.saveDraft')}
                    </span>
                  </Button>
                </TooltipTrigger>
                <TooltipContent>
                  {t('editor.saveDraft')}
                  <span className="ml-2 text-background/60">
                    {formatShortcut('Mod+S')}
                  </span>
                </TooltipContent>
              </Tooltip>
            )}
            <WorkflowActions
              transitions={transitions}
              mainKey={mainKey}
              emphasized={workflowIsNextStep}
              disabled={isDirty}
              onTransition={onTransition}
            />
            {!compact && (
              <span className="mx-1 h-5 w-px bg-border" aria-hidden="true" />
            )}
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon"
                  className={cn(
                    'text-muted-foreground',
                    settingsOpen && 'bg-accent text-foreground',
                  )}
                  aria-label={t('editor.entrySettings')}
                  aria-pressed={settingsOpen}
                  onClick={onToggleSettings}
                >
                  <SidebarSimple className="-scale-x-100" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                {settingsOpen
                  ? t('editor.hideSettings')
                  : t('editor.showSettings')}
              </TooltipContent>
            </Tooltip>
          </div>
        </div>
      </div>
      {compact && (
        <div className="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-4 py-1">
          {stageBadge}
          {localeSwitcher}
          <div className="ml-auto flex items-center gap-1">
            {secondaryActions}
          </div>
        </div>
      )}
    </>
  );
});
