import {
  Copy,
  PencilSimple,
  ToggleLeft,
  ToggleRight,
  Trash,
} from '@phosphor-icons/react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import type { FormActions } from '@/hooks/useFormActions';
import type { Form } from '@/lib/api';

/** The `…` menu of a form. `children` is the trigger button. */
export function FormActionsMenu({
  form,
  actions,
  showEdit = true,
  onDeleted,
  children,
}: {
  form: Form;
  actions: FormActions;
  /** Hide Edit where the page already shows an Edit button. */
  showEdit?: boolean;
  onDeleted?: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation(['forms', 'common']);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {showEdit && (
          <DropdownMenuItem asChild>
            <Link to={`/forms/${form.id}/edit`}>
              <PencilSimple className="h-4 w-4" />
              {t('common:actions.edit')}
            </Link>
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onClick={() => void actions.copyEndpoint(form)}>
          <Copy className="h-4 w-4" />
          {t('actions.copyEndpoint')}
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => actions.toggleActive(form)}>
          {form.is_active ? (
            <>
              <ToggleLeft className="h-4 w-4" />
              {t('actions.deactivate')}
            </>
          ) : (
            <>
              <ToggleRight className="h-4 w-4" />
              {t('actions.activate')}
            </>
          )}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          className="text-destructive"
          onClick={() => void actions.remove(form, onDeleted)}
        >
          <Trash className="h-4 w-4" />
          {t('common:actions.delete')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
