import { i18n } from '@/i18n';

export type ContentStageTone = 'neutral' | 'info' | 'success' | 'warning';

export type ContentStagePresentation = {
  label: string;
  tone: ContentStageTone;
  dotClass: string;
  chartColor: string;
};

// Built-in stages; their labels are `common:stages.<key>`.
const CONTENT_STAGE_TONES: Record<string, ContentStageTone> = {
  published: 'success',
  draft: 'neutral',
  in_review: 'warning',
  scheduled: 'info',
};

const toneColors: Record<
  ContentStageTone,
  Pick<ContentStagePresentation, 'dotClass' | 'chartColor'>
> = {
  neutral: {
    dotClass: 'bg-neutral-solid',
    chartColor: 'hsl(var(--neutral-solid))',
  },
  info: { dotClass: 'bg-info-solid', chartColor: 'hsl(var(--info-solid))' },
  success: {
    dotClass: 'bg-success-solid',
    chartColor: 'hsl(var(--success-solid))',
  },
  warning: {
    dotClass: 'bg-warning-solid',
    chartColor: 'hsl(var(--warning-solid))',
  },
};

/** Whether a stage has a fixed colour here rather than its own stored colour. */
export function isBuiltInContentStage(stageKey: string): boolean {
  return stageKey in CONTENT_STAGE_TONES;
}

/** How an archived entry shows, whichever stage it was in. */
export function archivedStagePresentation(): ContentStagePresentation {
  return {
    label: i18n.t('common:stages.archived'),
    tone: 'neutral',
    ...toneColors.neutral,
  };
}

export function contentStagePresentation(
  stageKey: string,
): ContentStagePresentation {
  const normalizedStage = stageKey || 'draft';
  const tone = CONTENT_STAGE_TONES[normalizedStage];
  // Custom workflow stages show their key; their names are workflow data.
  const label = tone
    ? i18n.t(`common:stages.${normalizedStage}` as 'common:stages.draft')
    : normalizedStage.replace(/_/g, ' ');
  const resolvedTone = tone ?? 'neutral';
  return { label, tone: resolvedTone, ...toneColors[resolvedTone] };
}
