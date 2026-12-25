import { CaretDown } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { type WorkflowTransition } from '@/lib/api';
import { cn } from '@/lib/utils';
import {
  transitionActionIcon,
  transitionDescription,
} from './transitionPresentation';

type WorkflowActionsProps = {
  transitions: WorkflowTransition[];
  /** The transition shown as the button; the rest go in the menu. */
  mainKey?: string;
  /** Filled while it is the screen's next step, outlined otherwise. */
  emphasized: boolean;
  /** Unsaved edits block transitions until they are saved. */
  disabled: boolean;
  onTransition: (transition: WorkflowTransition) => void;
};

/**
 * The entry's workflow steps as one split button: the step that moves it
 * furthest towards going live, and a menu with every other step the workflow
 * allows from the current stage, such as submitting for review.
 */
export function WorkflowActions({
  transitions,
  mainKey,
  emphasized,
  disabled,
  onTransition,
}: WorkflowActionsProps) {
  const { t } = useTranslation('content');
  const main =
    transitions.find((transition) => transition.key === mainKey) ??
    transitions[0];
  if (!main) return null;
  const others = transitions.filter((transition) => transition !== main);
  const MainIcon = transitionActionIcon(main);
  const primary = main.to_stage_key === 'draft' ? 'neutral' : 'default';
  const variant = emphasized ? primary : 'outline';

  return (
    <div className="inline-flex">
      <Button
        variant={variant}
        disabled={disabled}
        onClick={() => onTransition(main)}
        className={cn(others.length > 0 && 'rounded-r-none')}
      >
        <MainIcon />
        <span className="max-w-[32vw] truncate lg:max-w-52" title={main.name}>
          {main.name}
        </span>
      </Button>
      {others.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant={variant}
              size="icon"
              disabled={disabled}
              aria-label={t('editor.moreWorkflowActions')}
              className={cn(
                'w-8 rounded-l-none max-sm:w-9',
                emphasized
                  ? 'border-l-current/20'
                  : '-ml-px text-muted-foreground',
              )}
            >
              <CaretDown />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-72">
            {others.map((transition) => {
              const Icon = transitionActionIcon(transition);
              return (
                <DropdownMenuItem
                  key={transition.key}
                  onSelect={() => onTransition(transition)}
                  className="items-start gap-2.5 py-2"
                >
                  <Icon className="mt-0.5" />
                  <span className="min-w-0">
                    <span className="block font-medium">{transition.name}</span>
                    <span className="block text-xs text-muted-foreground">
                      {transitionDescription(transition)}
                    </span>
                  </span>
                </DropdownMenuItem>
              );
            })}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  );
}
