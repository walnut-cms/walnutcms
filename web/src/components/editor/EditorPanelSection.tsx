import { CaretDown } from '@phosphor-icons/react';
import * as React from 'react';

import {
  Section,
  SectionAction,
  SectionContent,
  SectionHeader,
  SectionTitle,
} from '@/components/ui/section';

type EditorPanelSectionProps = {
  title: React.ReactNode;
  /** A value or control shown on the title's row, such as the current stage. */
  action?: React.ReactNode;
  collapsible?: boolean;
  children?: React.ReactNode;
};

/**
 * One group in the editor's settings panel. The panel is narrow and holds many
 * groups, so the title is label-sized like the field labels in the writing
 * column, and the divider between groups runs the panel's full width.
 */
function EditorPanelSection({
  title,
  action,
  collapsible = false,
  children,
}: EditorPanelSectionProps) {
  const [expanded, setExpanded] = React.useState(true);
  const panelId = React.useId();
  return (
    <Section className="gap-3 px-4 py-5 first:pt-5 last:pb-5 sm:px-5">
      <SectionHeader>
        <SectionTitle className="text-sm font-medium leading-5">
          {collapsible ? (
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={panelId}
              onClick={() => setExpanded(!expanded)}
              className="flex w-full items-center justify-between gap-2 rounded-sm text-left focus-visible:outline-ring"
            >
              {title}
              <CaretDown
                className={
                  expanded
                    ? 'size-4 text-muted-foreground'
                    : 'size-4 -rotate-90 text-muted-foreground'
                }
              />
            </button>
          ) : (
            title
          )}
        </SectionTitle>
        {action && (
          <SectionAction className="self-center">{action}</SectionAction>
        )}
      </SectionHeader>
      {children && (
        <SectionContent
          id={panelId}
          hidden={!expanded}
          className="gap-3 [&[hidden]]:hidden"
        >
          {children}
        </SectionContent>
      )}
    </Section>
  );
}

export { EditorPanelSection };
