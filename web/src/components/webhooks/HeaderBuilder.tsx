import { Plus, Trash } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import type { WebhookHeader } from '@/lib/api';
import { getDraftKey, withDraftKey } from '@/lib/draftKey';

export function HeaderBuilder({
  headers,
  disabled,
  onChange,
}: {
  headers: WebhookHeader[];
  disabled: boolean;
  onChange: (headers: WebhookHeader[]) => void;
}) {
  const { t } = useTranslation(['webhooks', 'common']);
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  return (
    <div className="space-y-3">
      {headers.map((header, index) => (
        <div
          key={getDraftKey(header)}
          className="grid gap-2 rounded-lg border p-3 sm:grid-cols-[1fr_1.5fr_auto_auto]"
        >
          <Input
            placeholder={t('headers.namePlaceholder')}
            value={header.name}
            disabled={disabled}
            onChange={(event) =>
              onChange(
                headers.map((item, itemIndex) =>
                  itemIndex === index
                    ? { ...item, name: event.target.value.toLowerCase() }
                    : item,
                ),
              )
            }
          />
          <Input
            placeholder={
              header.is_secret && header.value === undefined
                ? t('headers.storedSecret')
                : t('headers.value')
            }
            type={header.is_secret ? 'password' : 'text'}
            value={header.value ?? ''}
            disabled={disabled}
            onChange={(event) =>
              onChange(
                headers.map((item, itemIndex) =>
                  itemIndex === index
                    ? { ...item, value: event.target.value || undefined }
                    : item,
                ),
              )
            }
          />
          <label className="flex items-center gap-2 whitespace-nowrap text-sm">
            <Checkbox
              checked={header.is_secret}
              disabled={disabled}
              onCheckedChange={(is_secret) =>
                onChange(
                  headers.map((item, itemIndex) =>
                    itemIndex === index
                      ? { ...item, is_secret: Boolean(is_secret) }
                      : item,
                  ),
                )
              }
            />
            {t('headers.secret')}
          </label>
          <Button
            type="button"
            size="icon"
            aria-label={t('headers.remove')}
            variant="ghost"
            disabled={disabled}
            onClick={async () => {
              // A header with nothing entered yet is removed without asking.
              const confirmed =
                (!header.name && !header.value) ||
                (await confirmDelete({
                  title: header.name
                    ? t('headers.removeNamedTitle', { name: header.name })
                    : t('headers.removeTitle'),
                  confirmLabel: t('common:actions.remove'),
                  description: removeOnSaveNote(),
                }));
              if (confirmed)
                onChange(headers.filter((_, itemIndex) => itemIndex !== index));
            }}
          >
            <Trash className="size-4" />
          </Button>
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        disabled={disabled || headers.length >= 20}
        onClick={() =>
          onChange([
            ...headers,
            withDraftKey({ name: '', value: '', is_secret: true }),
          ])
        }
      >
        <Plus className="size-4" /> {t('headers.add')}
      </Button>
      {confirmDeleteDialog}
    </div>
  );
}
