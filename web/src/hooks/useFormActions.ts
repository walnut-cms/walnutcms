import { toast } from 'sonner';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useDeleteForm, useSetFormActive } from '@/hooks/useForms';
import { useSite } from '@/hooks/useSites';
import { i18n } from '@/i18n';
import type { Form } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

const showError = (error: Error) => toast.error(errorMessage(error));

/**
 * The actions a form offers wherever it is shown: copy its public endpoint,
 * open or close it to submissions, and delete it. Render `dialog` once in the
 * calling component; it holds the delete confirmation.
 */
export function useFormActions(siteId: string) {
  const { data: site } = useSite(siteId);
  const setFormActive = useSetFormActive(siteId);
  const deleteForm = useDeleteForm(siteId);
  const { confirmDelete, dialog } = useConfirmDelete();

  const copyEndpoint = async (form: Form) => {
    const endpoint = `${site?.public_api_base_url || ''}/form/${form.slug}`;
    try {
      await navigator.clipboard.writeText(endpoint);
      toast.success(i18n.t('forms:actions.endpointCopied'));
    } catch {
      toast.error(i18n.t('common:copy.failed'));
    }
  };

  const toggleActive = (form: Form) =>
    setFormActive.mutate(
      { formId: form.id, isActive: !form.is_active },
      {
        onSuccess: () =>
          toast.success(
            i18n.t(
              form.is_active
                ? 'forms:actions.deactivated'
                : 'forms:actions.activated',
            ),
          ),
        onError: showError,
      },
    );

  const remove = async (form: Form, onDeleted?: () => void) => {
    const confirmed = await confirmDelete({
      title: i18n.t('forms:actions.deleteTitle', { name: form.name }),
      description: i18n.t('forms:actions.deleteDescription'),
    });
    if (!confirmed) return;
    deleteForm.mutate(form.id, {
      onSuccess: () => {
        toast.success(i18n.t('forms:actions.deleted'));
        onDeleted?.();
      },
      onError: showError,
    });
  };

  return { copyEndpoint, toggleActive, remove, dialog };
}

export type FormActions = ReturnType<typeof useFormActions>;
