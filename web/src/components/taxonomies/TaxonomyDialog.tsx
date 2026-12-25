import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Textarea } from '@/components/ui/textarea';
import { useCreateTaxonomy, useUpdateTaxonomy } from '@/hooks/useTaxonomies';
import type { TaxonomyDefinition } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

type TaxonomyDialogProps = {
  siteId: string;
  open: boolean;
  /** The taxonomy to edit, or null to create one. */
  taxonomy: TaxonomyDefinition | null;
  onOpenChange: (open: boolean) => void;
  onCreated: (taxonomyKey: string) => void;
};

export function TaxonomyDialog({
  open,
  onOpenChange,
  taxonomy,
  ...props
}: TaxonomyDialogProps) {
  const { t } = useTranslation('taxonomies');

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {taxonomy ? t('taxonomy.editTitle') : t('taxonomy.createTitle')}
          </DialogTitle>
        </DialogHeader>
        <TaxonomyForm
          key={taxonomy?.id}
          taxonomy={taxonomy}
          onClose={() => onOpenChange(false)}
          {...props}
        />
      </DialogContent>
    </Dialog>
  );
}

/** Mounted with the dialog, so each opening starts from the saved values. */
function TaxonomyForm({
  siteId,
  taxonomy,
  onCreated,
  onClose,
}: Pick<TaxonomyDialogProps, 'siteId' | 'taxonomy' | 'onCreated'> & {
  onClose: () => void;
}) {
  const { t } = useTranslation(['taxonomies', 'common']);
  const createTaxonomy = useCreateTaxonomy();
  const updateTaxonomy = useUpdateTaxonomy();
  const [form, setForm] = useState({
    key: taxonomy?.key ?? '',
    name: taxonomy?.name ?? '',
    description: taxonomy?.description ?? '',
    mode: taxonomy?.mode ?? 'flat',
  });
  const change = (values: Partial<typeof form>) =>
    setForm((current) => ({ ...current, ...values }));

  const save = async () => {
    if (!form.key.trim() || !form.name.trim()) {
      toast.error(t('taxonomy.required'));
      return;
    }

    const payload = {
      key: form.key.trim(),
      name: form.name.trim(),
      description: form.description.trim(),
      mode: form.mode,
    };

    try {
      if (taxonomy) {
        await updateTaxonomy.mutateAsync({
          siteId,
          taxonomyKey: taxonomy.key,
          payload,
        });
        toast.success(t('taxonomy.updated'));
      } else {
        await createTaxonomy.mutateAsync({ siteId, payload });
        toast.success(t('taxonomy.created'));
        onCreated(payload.key);
      }
      onClose();
    } catch (error) {
      toast.error(errorMessage(error, t('taxonomy.saveFailed')));
    }
  };

  return (
    <>
      <div className="space-y-4 py-2">
        <div className="space-y-2">
          <Label htmlFor="taxonomy-name">{t('taxonomy.fields.name')}</Label>
          <Input
            id="taxonomy-name"
            value={form.name}
            onChange={(event) => change({ name: event.target.value })}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="taxonomy-key">{t('taxonomy.fields.key')}</Label>
          <Input
            id="taxonomy-key"
            value={form.key}
            className="font-mono text-sm"
            onChange={(event) => change({ key: event.target.value })}
            disabled={Boolean(taxonomy?.is_system)}
          />
        </div>
        <div className="space-y-2">
          <Label>{t('taxonomy.fields.structure')}</Label>
          <Select
            value={form.mode}
            onValueChange={(value) =>
              change({ mode: value as TaxonomyDefinition['mode'] })
            }
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="flat">
                {t('taxonomy.structure.flat')}
              </SelectItem>
              <SelectItem value="hierarchical">
                {t('taxonomy.structure.hierarchical')}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-2">
          <Label htmlFor="taxonomy-description">
            {t('translations.description')}
          </Label>
          <Textarea
            id="taxonomy-description"
            value={form.description}
            className="resize-none"
            onChange={(event) => change({ description: event.target.value })}
            rows={3}
          />
        </div>
      </div>
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t('common:actions.cancel')}
        </Button>
        <Button onClick={save}>{t('taxonomy.save')}</Button>
      </DialogFooter>
    </>
  );
}
