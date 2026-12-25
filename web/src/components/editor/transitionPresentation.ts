import {
  CalendarBlank,
  GlobeSimple,
  ClockCounterClockwise as History,
  PaperPlaneTilt as Send,
} from '@phosphor-icons/react';
import { i18n } from '@/i18n';
import { type WorkflowTransition } from '@/lib/api';
import { contentStagePresentation } from '@/lib/contentStatus';

export function transitionActionIcon(
  transition: Pick<WorkflowTransition, 'key' | 'to_stage_key'> &
    Partial<Pick<WorkflowTransition, 'requires_schedule'>>,
) {
  if (transition.key === 'start_revision') return History;
  if (transition.key === 'unschedule') return CalendarBlank;
  if (transition.to_stage_key === 'published') return GlobeSimple;
  if (transition.requires_schedule || transition.to_stage_key === 'scheduled') {
    return CalendarBlank;
  }
  return Send;
}

/**
 * One line on what a transition does, shown under its name in the workflow
 * menu. Custom stages fall back to naming the stage the entry moves to.
 */
export function transitionDescription(transition: WorkflowTransition): string {
  const t = i18n.getFixedT(null, 'content');
  if (transition.key === 'start_revision') {
    return t('transitions.startRevision');
  }
  if (transition.key === 'unschedule') {
    return t('transitions.unschedule');
  }
  if (transition.to_stage_key === 'published') {
    return t('transitions.publish');
  }
  if (transition.requires_schedule || transition.to_stage_key === 'scheduled') {
    return t('transitions.schedule');
  }
  if (transition.to_stage_key === 'in_review') {
    return t('transitions.review');
  }
  if (transition.to_stage_key === 'draft') {
    return t('transitions.draft');
  }
  return t('transitions.moveTo', {
    stage: contentStagePresentation(transition.to_stage_key).label,
  });
}

/**
 * The transition that moves an entry furthest towards going live is the screen's
 * one primary action. The rest are listed in the menu beside it.
 */
export function primaryTransitionKey(
  transitions: WorkflowTransition[],
): string | undefined {
  const rank = (transition: WorkflowTransition) => {
    if (transition.to_stage_key === 'published') return 0;
    if (transition.to_stage_key === 'in_review') return 1;
    if (transition.requires_schedule) return 2;
    return 3;
  };
  return [...transitions].sort((a, b) => rank(a) - rank(b))[0]?.key;
}
