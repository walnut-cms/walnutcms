import { useTranslation } from 'react-i18next';
import { Label } from '@/components/ui/label';
import { i18n } from '@/i18n';
import { contentStagePresentation } from '@/lib/contentStatus';
import { formatDateTime } from '@/lib/format';
import { cn } from '@/lib/utils';
import { DateTimePicker } from './DateTimePicker';
import { EditorPanelSection } from './EditorPanelSection';

type PublishSectionProps = {
  isSaved: boolean;
  workflowName?: string;
  stageKey: string;
  hasPublishedVersion: boolean;
  /** The date readers see. */
  publishedAt?: string | null;
  /** When the live version went out. */
  lastPublishedAt?: string | null;
  entryScheduledAt?: string | null;
  /** Shows the schedule picker: a workflow step publishes at a set time. */
  canSchedule: boolean;
  scheduledAt: string;
  onScheduleChange: (value: string) => void;
  timeZoneLabel: string;
  disabled: boolean;
};

type StatusRow = { dotClass: string; title: string; detail?: string };

function stageDetail(
  stageKey: string,
  isSaved: boolean,
  hasPublishedVersion: boolean,
  entryScheduledAt?: string | null,
): string | undefined {
  const t = i18n.getFixedT(null, 'content');
  if (!isSaved) return t('publish.notSaved');
  switch (stageKey) {
    case 'draft':
      return hasPublishedVersion
        ? t('publish.draftChanges')
        : t('publish.notPublished');
    case 'in_review':
      return t('publish.inReview');
    case 'scheduled':
      return entryScheduledAt
        ? t('publish.goesLive', { date: formatDateTime(entryScheduledAt) })
        : t('publish.waiting');
    default:
      return undefined;
  }
}

/** The public date, and the last update when that was at another time. */
function liveDetail(
  publishedAt?: string | null,
  lastPublishedAt?: string | null,
): string {
  const t = i18n.getFixedT(null, 'content');
  if (!publishedAt) return t('publish.liveHint');
  const date = formatDateTime(publishedAt);
  const updated = lastPublishedAt ? formatDateTime(lastPublishedAt) : date;
  return updated === date
    ? t('publish.publishedAt', { date })
    : t('publish.updatedAt', { date, updated });
}

/**
 * Where the entry stands: the live version, if any, and the stage the working
 * copy is in, joined like a short timeline. The workflow steps themselves are
 * in the header; this section holds the time a scheduled step publishes at.
 */
export function PublishSection({
  isSaved,
  workflowName,
  stageKey,
  hasPublishedVersion,
  publishedAt,
  lastPublishedAt,
  entryScheduledAt,
  canSchedule,
  scheduledAt,
  onScheduleChange,
  timeZoneLabel,
  disabled,
}: PublishSectionProps) {
  const { t } = useTranslation('content');
  const stage = contentStagePresentation(stageKey);
  const rows: StatusRow[] = [];
  if (hasPublishedVersion) {
    rows.push({
      dotClass: 'bg-success-solid',
      title: t('publish.live'),
      detail: liveDetail(publishedAt, lastPublishedAt),
    });
  }
  if (stageKey !== 'published' || !hasPublishedVersion) {
    rows.push({
      dotClass: stage.dotClass,
      title: stage.label,
      detail: stageDetail(
        stageKey,
        isSaved,
        hasPublishedVersion,
        entryScheduledAt,
      ),
    });
  }

  return (
    <EditorPanelSection
      title={t('publish.title')}
      action={
        workflowName && (
          <span className="text-xs text-muted-foreground">{workflowName}</span>
        )
      }
    >
      <ol className="space-y-3">
        {rows.map((row, index) => (
          <li
            key={row.title}
            className="relative grid grid-cols-[8px_minmax(0,1fr)] gap-3"
          >
            {index < rows.length - 1 && (
              <span
                aria-hidden="true"
                className="absolute top-4 -bottom-3 left-[3.5px] w-px bg-border-strong"
              />
            )}
            <span
              aria-hidden="true"
              className={cn('mt-1.5 size-2 rounded-full', row.dotClass)}
            />
            <div className="min-w-0">
              <div className="text-sm font-medium">{row.title}</div>
              {row.detail && (
                <p className="text-xs text-muted-foreground">{row.detail}</p>
              )}
            </div>
          </li>
        ))}
      </ol>

      {canSchedule && (
        <div className="space-y-2 border-t border-border pt-4">
          <Label className="text-sm font-medium text-foreground">
            {t('publish.publishAt')}
          </Label>
          <DateTimePicker
            value={scheduledAt}
            onChange={onScheduleChange}
            disabled={disabled}
          />
          <p className="text-xs text-muted-foreground">
            {t('publish.timeZone', { zone: timeZoneLabel })}
          </p>
        </div>
      )}
    </EditorPanelSection>
  );
}
