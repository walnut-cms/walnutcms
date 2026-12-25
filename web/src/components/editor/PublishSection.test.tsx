import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { PublishSection } from './PublishSection';

describe('PublishSection', () => {
  const baseProps = {
    isSaved: true,
    canSchedule: false,
    scheduledAt: '',
    onScheduleChange: vi.fn(),
    timeZoneLabel: 'UTC',
    disabled: false,
  };

  it('shows the live version beside a revision in review', () => {
    render(
      <PublishSection
        {...baseProps}
        stageKey="in_review"
        hasPublishedVersion
        publishedAt="2026-12-03T10:00:00Z"
      />,
    );

    const rows = screen.getAllByRole('listitem');
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent('Live');
    expect(rows[1]).toHaveTextContent('In review');
    expect(rows[1]).toHaveTextContent('Waiting for a reviewer to approve it.');
  });

  it('shows one row for a published entry', () => {
    render(
      <PublishSection
        {...baseProps}
        stageKey="published"
        hasPublishedVersion
        publishedAt="2026-12-03T10:00:00Z"
      />,
    );

    const rows = screen.getAllByRole('listitem');
    expect(rows).toHaveLength(1);
    expect(rows[0]).toHaveTextContent('Live');
  });

  it('tells the first publish from the latest update', () => {
    const { rerender } = render(
      <PublishSection
        {...baseProps}
        stageKey="published"
        hasPublishedVersion
        publishedAt="2026-01-03T10:00:00Z"
        lastPublishedAt="2026-01-03T10:00:00Z"
      />,
    );
    expect(screen.queryByText(/Last updated/)).not.toBeInTheDocument();

    rerender(
      <PublishSection
        {...baseProps}
        stageKey="published"
        hasPublishedVersion
        publishedAt="2026-01-03T10:00:00Z"
        lastPublishedAt="2026-11-20T10:00:00Z"
      />,
    );
    expect(
      screen.getByText(/Published .*2026.* Last updated .*2026/),
    ).toBeInTheDocument();
  });

  it('only shows the schedule picker when a step publishes at a set time', () => {
    const { rerender } = render(
      <PublishSection
        {...baseProps}
        stageKey="draft"
        hasPublishedVersion={false}
      />,
    );
    expect(
      screen.queryByRole('button', { name: 'Select date and time' }),
    ).not.toBeInTheDocument();

    rerender(
      <PublishSection
        {...baseProps}
        canSchedule
        stageKey="draft"
        hasPublishedVersion={false}
      />,
    );
    expect(
      screen.getByRole('button', { name: 'Select date and time' }),
    ).toBeInTheDocument();
  });
});
