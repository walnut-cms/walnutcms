import { DownloadSimple } from '@phosphor-icons/react';
import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { useExportFormResponses, useFormResponses } from '@/hooks/useForms';
import type { Form, FormExportColumns, FormResponseFilters } from '@/lib/api';
import { cn, errorMessage } from '@/lib/utils';

type ExtraColumn = FormExportColumns['include'][number];

/** Picks the columns of a CSV of the responses the page is showing. */
export function ExportResponsesDialog({
  siteId,
  form,
  filters,
  narrowed,
  total,
  showLanguage,
  onClose,
}: {
  siteId: string;
  form: Form;
  filters: FormResponseFilters;
  /** Whether the filters leave some of the form's responses out. */
  narrowed: boolean;
  /** Matching responses, including spam. */
  total: number;
  showLanguage: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation(['forms', 'common']);
  const id = useId();
  const fields = form.schema?.fields ?? [];
  const extras: { key: ExtraColumn; label: string }[] = [
    { key: 'submitted_at', label: t('responses.submitted') },
    ...(showLanguage
      ? [{ key: 'locale' as const, label: t('responses.language') }]
      : []),
  ];
  const [pickedExtras, setPickedExtras] = useState<Set<ExtraColumn>>(
    () => new Set(extras.map(({ key }) => key)),
  );
  const [pickedFields, setPickedFields] = useState<Set<string>>(
    () => new Set(fields.map(({ key }) => key)),
  );
  const { data: exportable } = useFormResponses(siteId, form.id, {
    ...filters,
    spam: false,
    limit: 1,
    offset: 0,
  });
  const exportResponses = useExportFormResponses(siteId, form);

  const count = exportable?.total;
  const spam = count === undefined ? 0 : Math.max(0, total - count);
  const pickedCount = pickedExtras.size + pickedFields.size;
  const allPicked = pickedCount === extras.length + fields.length;

  const pickAll = (all: boolean) => {
    setPickedExtras(new Set(all ? extras.map(({ key }) => key) : []));
    setPickedFields(new Set(all ? fields.map(({ key }) => key) : []));
  };

  const download = () =>
    exportResponses.mutate(
      {
        filters,
        columns: {
          fields: fields
            .filter(({ key }) => pickedFields.has(key))
            .map(({ key }) => key),
          include: [...pickedExtras],
        },
      },
      {
        onSuccess: onClose,
        onError: (error) =>
          toast.error(errorMessage(error, t('responses.export.failed'))),
      },
    );

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('responses.export.title')}</DialogTitle>
          <DialogDescription>
            {count === undefined
              ? t('responses.export.counting')
              : narrowed
                ? t('responses.export.matching', { count })
                : t('responses.export.all', { count })}
            {spam > 0 && ` ${t('responses.export.spam', { count: spam })}`}
          </DialogDescription>
        </DialogHeader>
        <fieldset className="grid min-w-0">
          <legend className="sr-only">{t('responses.export.columns')}</legend>
          <ColumnOption
            id={`${id}-all`}
            label={t('responses.export.allColumns')}
            checked={allPicked || (pickedCount > 0 && 'indeterminate')}
            onChange={() => pickAll(!allPicked)}
            className="border-b border-border pb-2 font-medium"
          />
          <div className="max-h-[min(50vh,22rem)] overflow-y-auto pt-1">
            {extras.map(({ key, label }) => (
              <ColumnOption
                key={key}
                id={`${id}-extra-${key}`}
                label={label}
                checked={pickedExtras.has(key)}
                onChange={() => setPickedExtras(toggled(pickedExtras, key))}
              />
            ))}
            {fields.map(({ key, label }) => (
              <ColumnOption
                key={key}
                id={`${id}-field-${key}`}
                label={label}
                checked={pickedFields.has(key)}
                onChange={() => setPickedFields(toggled(pickedFields, key))}
              />
            ))}
          </div>
        </fieldset>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t('common:actions.cancel')}
          </Button>
          <Button
            onClick={download}
            // A file needs an answer in it, and without one the server would
            // send every field.
            disabled={
              !count || pickedFields.size === 0 || exportResponses.isPending
            }
          >
            <DownloadSimple className="h-4 w-4" />
            {t('responses.export.button')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function toggled<T>(set: Set<T>, value: T): Set<T> {
  const next = new Set(set);
  if (!next.delete(value)) next.add(value);
  return next;
}

function ColumnOption({
  id,
  label,
  checked,
  onChange,
  className,
}: {
  id: string;
  label: string;
  checked: boolean | 'indeterminate';
  onChange: () => void;
  className?: string;
}) {
  return (
    <div className={cn('flex items-center gap-2.5 text-sm', className)}>
      <Checkbox id={id} checked={checked} onCheckedChange={onChange} />
      <label htmlFor={id} className="min-w-0 flex-1 truncate py-1.5">
        {label}
      </label>
    </div>
  );
}
