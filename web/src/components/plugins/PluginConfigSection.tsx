import type { ComponentProps, ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label, RequiredMark } from '@/components/ui/label';

export function PluginConfigSection({
  icon,
  title,
  loading,
  saving,
  onSave,
  children,
}: {
  icon: ReactNode;
  title: string;
  loading: boolean;
  saving: boolean;
  onSave: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation('plugins');
  return (
    <div>
      <h3 className="mb-4 flex items-center gap-2 text-sm font-medium">
        {icon}
        {title}
      </h3>

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('config.loading')}</p>
      ) : (
        <div className="space-y-4">
          {children}
          <div className="flex justify-end pt-1">
            <Button size="sm" onClick={onSave} disabled={saving}>
              {t('config.save')}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Labelled input; `hint` renders below it (e.g. "already configured"). */
export function PluginConfigField({
  id,
  label,
  hint,
  required,
  optional,
  ...inputProps
}: ComponentProps<typeof Input> & {
  id: string;
  label: string;
  hint?: string | false;
  optional?: boolean;
}) {
  const { t } = useTranslation('plugins');
  return (
    <div className="grid content-start gap-1.5">
      <div className="flex items-center gap-1">
        <Label htmlFor={id}>
          {optional ? t('config.optional', { label }) : label}
        </Label>
        {required && <RequiredMark />}
      </div>
      <Input id={id} required={required} {...inputProps} />
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  );
}
