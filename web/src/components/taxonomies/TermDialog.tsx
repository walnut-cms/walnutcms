import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { TermSelect } from '@/components/taxonomies/TermPicker';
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
import { Textarea } from '@/components/ui/textarea';
import {
  useCreateTaxonomyTerm,
  useUpdateTaxonomyTerm,
} from '@/hooks/useTaxonomies';
import type { TaxonomyDefinition, TaxonomyTerm } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

type TermDialogProps = {
  siteId: string;
  taxonomy: TaxonomyDefinition;
  open: boolean;
  /** The term to edit, or null to create one. */
  term: TaxonomyTerm | null;
  onOpenChange: (open: boolean) => void;
};

export function TermDialog({
  open,
  onOpenChange,
  term,
  ...props
}: TermDialogProps) {
  const { t } = useTranslation('taxonomies');

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {term ? t('term.editTitle') : t('term.addTitle')}
          </DialogTitle>
        </DialogHeader>
        <TermForm
          key={term?.id}
          term={term}
          onClose={() => onOpenChange(false)}
          {...props}
        />
      </DialogContent>
    </Dialog>
  );
}

/** Mounted with the dialog, so each opening starts from the saved values. */
function TermForm({
  siteId,
  taxonomy,
  term,
  onClose,
}: Pick<TermDialogProps, 'siteId' | 'taxonomy' | 'term'> & {
  onClose: () => void;
}) {
  const { t } = useTranslation(['taxonomies', 'common']);
  const createTerm = useCreateTaxonomyTerm();
  const updateTerm = useUpdateTaxonomyTerm();
  const [form, setForm] = useState({
    name: term?.name ?? '',
    slug: term?.slug ?? '',
    description: term?.description ?? '',
    parentId: term?.parent_id ?? '',
  });
  const change = (values: Partial<typeof form>) =>
    setForm((current) => ({ ...current, ...values }));

  const save = async () => {
    if (!form.name.trim()) {
      toast.error(t('term.nameRequired'));
      return;
    }

    const target = { siteId, taxonomyKey: taxonomy.key };
    const payload = {
      name: form.name.trim(),
      slug: form.slug.trim(),
      description: form.description.trim(),
      parent_id: form.parentId || null,
    };

    try {
      if (term) {
        await updateTerm.mutateAsync({ ...target, termId: term.id, payload });
        toast.success(t('term.updated'));
      } else {
        await createTerm.mutateAsync({ ...target, payload });
        toast.success(t('term.created'));
      }
      onClose();
    } catch (error) {
      toast.error(errorMessage(error, t('term.saveFailed')));
    }
  };

  return (
    <>
      <div className="space-y-4 py-2">
        <div className="space-y-2">
          <Label htmlFor="term-name">{t('translations.name')}</Label>
          <Input
            id="term-name"
            value={form.name}
            onChange={(event) => change({ name: event.target.value })}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="term-slug">{t('translations.slug')}</Label>
          <Input
            id="term-slug"
            value={form.slug}
            className="font-mono text-sm"
            onChange={(event) => change({ slug: event.target.value })}
            placeholder={t('term.slugPlaceholder')}
          />
        </div>
        {taxonomy.mode === 'hierarchical' && (
          <div className="space-y-2">
            <Label htmlFor="term-parent">{t('term.parent')}</Label>
            <TermSelect
              id="term-parent"
              siteId={siteId}
              taxonomyKey={taxonomy.key}
              label={t('term.parent')}
              placeholder={t('term.parent')}
              clearLabel={t('term.noParent')}
              searchPlaceholder={t('term.search')}
              selectedTermIds={form.parentId ? [form.parentId] : []}
              excludedTermId={term?.id}
              onChange={([parentId = '']) => change({ parentId })}
            />
          </div>
        )}
        <div className="space-y-2">
          <Label htmlFor="term-description">
            {t('translations.description')}
          </Label>
          <Textarea
            id="term-description"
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
        <Button onClick={save}>{t('term.save')}</Button>
      </DialogFooter>
    </>
  );
}
