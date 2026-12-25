import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { WorkflowTransition } from '@/lib/api';
import { WorkflowActions } from './WorkflowActions';

const transition = (
  key: string,
  name: string,
  toStage: string,
  requiresSchedule = false,
): WorkflowTransition => ({
  key,
  name,
  from_stage_key: 'draft',
  to_stage_key: toStage,
  allowed_roles: ['admin'],
  requires_schedule: requiresSchedule,
});

const transitions = [
  transition('submit_for_review', 'Submit for review', 'in_review'),
  transition('publish', 'Publish', 'published'),
  transition('schedule', 'Schedule', 'scheduled', true),
];

describe('WorkflowActions', () => {
  it('shows the main step as a button and the other steps in its menu', async () => {
    const user = userEvent.setup();
    const onTransition = vi.fn();
    render(
      <WorkflowActions
        transitions={transitions}
        mainKey="publish"
        emphasized
        disabled={false}
        onTransition={onTransition}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Publish' }));
    expect(onTransition).toHaveBeenLastCalledWith(transitions[1]);

    await user.click(
      screen.getByRole('button', { name: 'More workflow actions' }),
    );
    const review = await screen.findByRole('menuitem', {
      name: /Submit for review/,
    });
    expect(review).toHaveTextContent('Send it to a reviewer for approval.');
    expect(
      screen.queryByRole('menuitem', { name: /^Publish/ }),
    ).not.toBeInTheDocument();

    await user.click(review);
    expect(onTransition).toHaveBeenLastCalledWith(transitions[0]);
  });

  it('shows a single step without a menu', () => {
    render(
      <WorkflowActions
        transitions={[transitions[0]]}
        mainKey="submit_for_review"
        emphasized
        disabled={false}
        onTransition={vi.fn()}
      />,
    );

    expect(
      screen.getByRole('button', { name: 'Submit for review' }),
    ).toBeEnabled();
    expect(
      screen.queryByRole('button', { name: 'More workflow actions' }),
    ).not.toBeInTheDocument();
  });

  it('blocks every step while there are unsaved edits', () => {
    render(
      <WorkflowActions
        transitions={transitions}
        mainKey="publish"
        emphasized={false}
        disabled
        onTransition={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: 'Publish' })).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'More workflow actions' }),
    ).toBeDisabled();
  });
});
