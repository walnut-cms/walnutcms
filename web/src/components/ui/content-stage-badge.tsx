import type * as React from 'react';

import type { ContentStagePresentation } from '@/lib/contentStatus';
import { cn } from '@/lib/utils';
import { StatusBadge } from './status-badge';

type ContentStageBadgeProps = Omit<
  React.ComponentProps<typeof StatusBadge>,
  'tone' | 'children'
> & {
  stage: Pick<ContentStagePresentation, 'label' | 'tone' | 'dotClass'>;
};

function ContentStageBadge({ stage, ...props }: ContentStageBadgeProps) {
  return (
    <StatusBadge tone={stage.tone} {...props}>
      <span
        className={cn('h-1.5 w-1.5 rounded-full', stage.dotClass)}
        aria-hidden="true"
      />
      {stage.label}
    </StatusBadge>
  );
}

export { ContentStageBadge };
