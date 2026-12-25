import { ArrowLeft } from '@phosphor-icons/react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Button } from '@/components/ui/button';
import { CopyField } from '@/components/ui/copy-field';
import { ThemeToggle } from '@/components/ui/theme-toggle';
import { cn } from '@/lib/utils';

/** Which way the flow moved, so the next step slides in from that side. */
export type StepDirection = 'forward' | 'back';

/**
 * The full-screen frame for first-run screens: brand and theme toggle on top,
 * one narrow column of content below.
 */
export function OnboardingShell({
  actions,
  children,
}: {
  /** Extra header controls, shown before the theme toggle. */
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="flex min-h-dvh flex-col bg-background">
      <header className="flex items-center justify-between px-4 py-4 sm:px-8">
        <div className="flex items-center gap-2.5">
          <BrandIcon className="size-5" />
          <span className="font-display font-semibold">WalnutCMS</span>
        </div>
        <div className="flex items-center gap-1">
          {actions}
          <ThemeToggle />
        </div>
      </header>
      <main className="flex flex-1 justify-center px-4 pt-6 pb-16 sm:px-6 sm:pt-[10vh]">
        <div className="w-full max-w-[400px]">{children}</div>
      </main>
    </div>
  );
}

export function StepProgress({
  steps,
  current,
}: {
  steps: readonly string[];
  current: number;
}) {
  const { t } = useTranslation('auth');
  return (
    <div className="mb-10">
      <ol aria-label={t('onboarding.progress')} className="flex gap-1.5">
        {steps.map((label, index) => (
          <li
            key={label}
            aria-current={index === current ? 'step' : undefined}
            className="h-1 flex-1 overflow-hidden rounded-full bg-border"
          >
            <span className="sr-only">
              {index < current ? t('onboarding.stepDone', { label }) : label}
            </span>
            <span
              aria-hidden="true"
              className="block h-full origin-left bg-primary transition-transform duration-500 ease-out"
              style={{ transform: `scaleX(${index <= current ? 1 : 0})` }}
            />
          </li>
        ))}
      </ol>
      <p className="mt-3 text-xs text-muted-foreground">
        {t('onboarding.stepOf', { current: current + 1, total: steps.length })}
        <span aria-hidden="true"> · </span>
        <span className="text-foreground">{steps[current]}</span>
      </p>
    </div>
  );
}

/**
 * One screen of a first-run flow. Give it a `key` per step so it remounts and
 * plays its entrance when the step changes.
 */
export function OnboardingStep({
  direction = 'forward',
  icon,
  mark,
  eyebrow,
  title,
  description,
  children,
  className,
}: {
  direction?: StepDirection;
  /** A small glyph, shown in a framed tile above the title. */
  icon?: ReactNode;
  /** Artwork shown above the title as is, in place of `icon`. */
  mark?: ReactNode;
  /** A short line above the title, such as the result of the last step. */
  eyebrow?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
  className?: string;
}) {
  return (
    <section className={cn('step-enter', className)} data-direction={direction}>
      {mark}
      {icon && !mark && (
        <div className="mb-6 flex size-11 items-center justify-center rounded-xl border border-border bg-card text-foreground shadow-surface [&_svg]:size-5">
          {icon}
        </div>
      )}
      {eyebrow && (
        <div className="mb-3 flex items-center gap-1.5 text-sm text-success [&_svg]:size-4">
          {eyebrow}
        </div>
      )}
      <h1 className="font-display text-xl font-semibold tracking-tight sm:text-3xl">
        {title}
      </h1>
      {description && (
        <p className="mt-2 text-sm text-muted-foreground">{description}</p>
      )}
      {children && <div className="mt-8">{children}</div>}
    </section>
  );
}

/**
 * The step's actions: an optional Back on the left and the actions on the
 * right. Without a Back, the actions stack and take the full width.
 */
export function StepActions({
  onBack,
  backDisabled,
  children,
}: {
  onBack?: () => void;
  backDisabled?: boolean;
  children: ReactNode;
}) {
  const { t } = useTranslation('auth');
  return (
    <div className="mt-8 flex items-center gap-3">
      {onBack && (
        <Button
          type="button"
          variant="ghost"
          onClick={onBack}
          disabled={backDisabled}
        >
          <ArrowLeft />
          {t('onboarding.back')}
        </Button>
      )}
      <div
        className={cn(
          'flex flex-1 gap-2',
          onBack ? 'justify-end' : 'flex-col [&>*]:w-full',
        )}
      >
        {children}
      </div>
    </div>
  );
}

export function CommandSnippet({
  command,
  label,
}: {
  command: string;
  label?: string;
}) {
  const { t } = useTranslation('auth');
  return (
    <CopyField value={command} label={label ?? t('onboarding.copyCommand')} />
  );
}
