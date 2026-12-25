import type * as React from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { CardHeading } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { cn } from '@/lib/utils';

/**
 * A settings group in the Linear style: the title and description sit on the
 * page, the setting rows sit in one flat frame split by hairlines, and the
 * group's own status and save sit under the frame. It deliberately differs
 * from the shared shell-and-well `Card`, which suits content, not form rows.
 */
export function SettingsCard({
  title,
  description,
  action,
  footer,
  children,
  contentClassName,
}: {
  title: string;
  description?: React.ReactNode;
  action?: React.ReactNode;
  footer?: React.ReactNode;
  children: React.ReactNode;
  contentClassName?: string;
}) {
  return (
    <section data-slot="settings-card" className="space-y-3">
      <div className="flex items-end justify-between gap-4">
        <CardHeading title={title} description={description} level={3} />
        {action && <div className="shrink-0">{action}</div>}
      </div>
      <div
        className={cn(
          'divide-y divide-border overflow-hidden rounded-xl border border-border bg-card text-card-foreground',
          contentClassName,
        )}
      >
        {children}
      </div>
      {footer}
    </section>
  );
}

export function SettingsCardFooter({
  className,
  ...props
}: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="settings-card-footer"
      className={cn(
        'flex min-h-8 flex-wrap items-center gap-x-4 gap-y-2',
        className,
      )}
      {...props}
    />
  );
}

/**
 * The status and save row under a settings group that saves its own
 * settings. The note on the left says what saving does, or that there are
 * unsaved edits.
 */
export function SettingsSaveFooter({
  dirty,
  invalid = false,
  saving,
  onSave,
  onReset,
  note,
  saveLabel,
  children,
}: {
  dirty: boolean;
  invalid?: boolean;
  saving: boolean;
  onSave: () => void;
  onReset?: () => void;
  note?: React.ReactNode;
  saveLabel?: string;
  /** Extra actions placed before the save button. */
  children?: React.ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <SettingsCardFooter>
      <p className="min-w-0 flex-1 text-sm text-muted-foreground" role="status">
        {dirty ? (
          <span className="font-medium text-foreground">{t('unsaved')}</span>
        ) : (
          note
        )}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        {children}
        {dirty && onReset && (
          <Button variant="ghost" size="sm" onClick={onReset} disabled={saving}>
            {t('actions.discard')}
          </Button>
        )}
        <Button
          size="sm"
          onClick={onSave}
          disabled={!dirty || invalid || saving}
        >
          {saving ? t('actions.saving') : (saveLabel ?? t('actions.save'))}
        </Button>
      </div>
    </SettingsCardFooter>
  );
}

export function descriptionId(controlId: string) {
  return `${controlId}-description`;
}

export function errorId(controlId: string) {
  return `${controlId}-error`;
}

/**
 * One setting in a card: its label and description, and its control. The
 * control sits beside the text on wider screens, or under it when `stacked`.
 * Give the control `id={controlId}` and `aria-describedby` from
 * `describedBy(controlId, error)`.
 */
export function SettingRow({
  controlId,
  label,
  description,
  error,
  stacked = false,
  children,
}: {
  controlId?: string;
  label: string;
  description?: React.ReactNode;
  error?: string;
  stacked?: boolean;
  children?: React.ReactNode;
}) {
  return (
    <div
      className={cn(
        'flex flex-col gap-3 px-5 py-4 sm:px-6',
        !stacked && 'sm:flex-row sm:items-start sm:justify-between sm:gap-8',
      )}
    >
      <div className="min-w-0 space-y-0.5 sm:max-w-xl">
        {controlId ? (
          <Label htmlFor={controlId}>{label}</Label>
        ) : (
          <p className="text-sm font-medium leading-5">{label}</p>
        )}
        {description && (
          <p
            id={controlId ? descriptionId(controlId) : undefined}
            className="text-sm text-muted-foreground"
          >
            {description}
          </p>
        )}
        {error && controlId && (
          <p id={errorId(controlId)} className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      {children && (
        <div className={cn('shrink-0', stacked && 'min-w-0')}>{children}</div>
      )}
    </div>
  );
}

export function SwitchRow({
  id,
  label,
  description,
  checked,
  onChange,
  disabled,
}: {
  id: string;
  label: string;
  description: React.ReactNode;
  checked: boolean;
  onChange: (value: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <SettingRow controlId={id} label={label} description={description}>
      <Switch
        id={id}
        checked={checked}
        onCheckedChange={onChange}
        disabled={disabled}
        aria-describedby={describedBy(id)}
      />
    </SettingRow>
  );
}

export function describedBy(controlId: string, error?: string) {
  return [descriptionId(controlId), error ? errorId(controlId) : null]
    .filter(Boolean)
    .join(' ');
}

/**
 * A whole-number input with its unit shown inside the field. An empty or
 * unparseable entry reports `NaN`, which `rangeError` flags.
 */
export function NumberField({
  id,
  value,
  onChange,
  unit,
  min,
  max,
  error,
  className,
}: {
  id: string;
  value: number;
  onChange: (value: number) => void;
  unit: string;
  min: number;
  max: number;
  error?: string;
  className?: string;
}) {
  const unitId = `${id}-unit`;
  return (
    <div className={cn('relative w-full sm:w-40', className)}>
      <Input
        id={id}
        type="number"
        inputMode="numeric"
        min={min}
        max={max}
        step={1}
        value={Number.isNaN(value) ? '' : value}
        onChange={(event) =>
          onChange(
            event.target.value === '' ? Number.NaN : Number(event.target.value),
          )
        }
        aria-invalid={error ? true : undefined}
        aria-describedby={`${describedBy(id, error)} ${unitId}`}
        className="pr-14 tabular-nums"
      />
      <span
        id={unitId}
        className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-sm text-muted-foreground"
      >
        {unit}
      </span>
    </div>
  );
}
