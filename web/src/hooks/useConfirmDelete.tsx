import {
  type ReactNode,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { i18n } from '@/i18n';

/** Description for removing part of a draft that is only kept on save. */
export const removeOnSaveNote = () => i18n.t('confirm.removeOnSave');

export interface ConfirmDeleteOptions {
  /**
   * The question, naming the action and what it acts on, such as
   * `t('common:confirm.deleteTitle', { subject })` ("Delete “Home”?").
   */
  title: string;
  /** What else the action does. Defaults to saying it cannot be undone. */
  description?: ReactNode;
  /** More to know before answering, shown below the description. */
  details?: ReactNode;
  /** Label of the confirming button. Defaults to "Delete". */
  confirmLabel?: string;
  /** Use `default` for an action that can be undone, such as archiving. */
  variant?: 'destructive' | 'default';
}

/**
 * Asks before deleting something, or before another destructive action.
 * `confirmDelete` resolves `true` once the person confirms and `false` when
 * they cancel; render `dialog` once in the calling component.
 */
export function useConfirmDelete() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  // Kept after closing so the dialog does not go blank while it animates out.
  const [options, setOptions] = useState<ConfirmDeleteOptions | null>(null);
  const resolver = useRef<((confirmed: boolean) => void) | null>(null);

  const settle = useCallback((confirmed: boolean) => {
    const resolve = resolver.current;
    resolver.current = null;
    setOpen(false);
    resolve?.(confirmed);
  }, []);

  const confirmDelete = useCallback((next: ConfirmDeleteOptions) => {
    resolver.current?.(false);
    setOptions(next);
    setOpen(true);
    return new Promise<boolean>((resolve) => {
      resolver.current = resolve;
    });
  }, []);

  useEffect(
    () => () => {
      resolver.current?.(false);
      resolver.current = null;
    },
    [],
  );

  const dialog = (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) settle(false);
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-words">
            {options?.title}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {options?.description ?? t('confirm.cannotUndo')}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {options?.details && (
          <div className="min-w-0 space-y-2 text-sm">{options.details}</div>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel>{t('actions.cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant={options?.variant ?? 'destructive'}
            onClick={() => settle(true)}
          >
            {options?.confirmLabel ?? t('actions.delete')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );

  return { confirmDelete, dialog };
}
