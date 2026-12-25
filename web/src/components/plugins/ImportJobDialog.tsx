import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { useStartPluginImport } from '@/hooks/usePlugins';
import type { PluginImportJobSpec, PluginSummary } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

type ImportValues = Record<string, string | boolean>;

function defaultValues(
  spec: PluginImportJobSpec | null | undefined,
): ImportValues {
  const values: ImportValues = {};
  for (const option of spec?.options ?? []) {
    values[option.key] =
      option.default ?? (option.type === 'boolean' ? false : '');
  }
  return values;
}

/** Collects the source file and options a sidecar's import job declares.
 * Mount it with a `key` per plugin so the form resets between imports. */
export function ImportJobDialog({
  plugin,
  onClose,
}: {
  plugin: PluginSummary | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation(['plugins', 'common']);
  const spec = plugin?.import_job;
  const startImport = useStartPluginImport();
  const [file, setFile] = useState<File | null>(null);
  const [values, setValues] = useState(() => defaultValues(spec));

  const setValue = (key: string, value: string | boolean) =>
    setValues((current) => ({ ...current, [key]: value }));

  const submit = () => {
    if (!plugin || !file || !spec) {
      toast.error(t('import.selectFile'));
      return;
    }
    const formData = new FormData();
    formData.append(spec.file.field, file);
    for (const option of spec.options ?? []) {
      formData.append(option.key, String(values[option.key] ?? ''));
    }
    startImport.mutate(
      { pluginId: plugin.id, formData },
      {
        onSuccess: () => {
          onClose();
          toast.success(t('import.queued'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog open={!!plugin} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {t('import.start', {
              title: spec?.title ?? t('import.contentImport'),
            })}
          </DialogTitle>
          <DialogDescription>
            {spec?.description ?? t('import.chooseFile')}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <div className="grid gap-1.5">
            <Label htmlFor="import-source" className="text-xs">
              {spec?.file.label ?? t('import.source')}
            </Label>
            <Input
              id="import-source"
              type="file"
              accept={spec?.file.accept?.join(',')}
              onChange={(event) => setFile(event.target.files?.[0] ?? null)}
            />
          </div>
          {(spec?.options ?? []).map((option) =>
            option.type === 'boolean' ? (
              <div
                key={option.key}
                className="flex items-center justify-between rounded-xl border border-border/50 px-4 py-3"
              >
                <div>
                  <p className="text-sm font-medium">{option.label}</p>
                  {option.description && (
                    <p className="text-xs text-muted-foreground">
                      {option.description}
                    </p>
                  )}
                </div>
                <Switch
                  checked={Boolean(values[option.key])}
                  onCheckedChange={(checked) => setValue(option.key, checked)}
                />
              </div>
            ) : (
              <div key={option.key} className="grid gap-1.5">
                <Label htmlFor={`import-${option.key}`} className="text-xs">
                  {option.label}
                </Label>
                <Input
                  id={`import-${option.key}`}
                  type={option.type === 'url' ? 'url' : 'text'}
                  required={option.required}
                  placeholder={option.placeholder}
                  value={String(values[option.key] ?? '')}
                  onChange={(event) => setValue(option.key, event.target.value)}
                />
                {option.description && (
                  <p className="text-xs text-muted-foreground">
                    {option.description}
                  </p>
                )}
              </div>
            ),
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t('common:actions.cancel')}
          </Button>
          <Button
            onClick={submit}
            disabled={startImport.isPending || !file || !spec}
          >
            {startImport.isPending ? t('import.uploading') : t('import.submit')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
