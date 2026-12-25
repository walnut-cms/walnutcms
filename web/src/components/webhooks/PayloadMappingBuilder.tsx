import { Plus, Trash } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import type { WebhookPayloadMapping } from '@/lib/api';
import { getDraftKey, withDraftKey } from '@/lib/draftKey';

export function PayloadMappingBuilder({
  mappings,
  sourcePaths,
  disabled,
  onChange,
}: {
  mappings: WebhookPayloadMapping[];
  sourcePaths: string[];
  disabled: boolean;
  onChange: (mappings: WebhookPayloadMapping[]) => void;
}) {
  const { t } = useTranslation(['webhooks', 'common']);
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const update = (index: number, patch: Partial<WebhookPayloadMapping>) =>
    onChange(
      mappings.map((mapping, itemIndex) =>
        itemIndex === index ? { ...mapping, ...patch } : mapping,
      ),
    );
  return (
    <div className="space-y-3">
      {mappings.map((mapping, index) => (
        <div
          key={getDraftKey(mapping)}
          className="grid gap-2 rounded-lg border p-3 lg:grid-cols-[1fr_8rem_1.4fr_auto]"
        >
          <Input
            placeholder={t('mapping.targetPlaceholder')}
            value={mapping.target_path}
            disabled={disabled}
            onChange={(event) =>
              update(index, { target_path: event.target.value })
            }
          />
          <Select
            value={mapping.kind}
            disabled={disabled}
            onValueChange={(kind: 'source' | 'literal') =>
              update(index, { kind, source_path: '', literal: '' })
            }
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="source">{t('mapping.source')}</SelectItem>
              <SelectItem value="literal">{t('mapping.literal')}</SelectItem>
            </SelectContent>
          </Select>
          {mapping.kind === 'source' ? (
            <Select
              value={mapping.source_path}
              disabled={disabled}
              onValueChange={(source_path) => update(index, { source_path })}
            >
              <SelectTrigger>
                <SelectValue placeholder={t('mapping.selectSource')} />
              </SelectTrigger>
              <SelectContent>
                {sourcePaths.map((path) => (
                  <SelectItem key={path} value={path}>
                    {path}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            <LiteralInput
              value={mapping.literal}
              disabled={disabled}
              onChange={(literal) => update(index, { literal })}
            />
          )}
          <Button
            type="button"
            size="icon"
            aria-label={t('mapping.remove')}
            variant="ghost"
            disabled={disabled}
            onClick={async () => {
              // A mapping with no target yet is removed without asking.
              const confirmed =
                !mapping.target_path ||
                (await confirmDelete({
                  title: t('mapping.removeTitle', {
                    target: mapping.target_path,
                  }),
                  confirmLabel: t('common:actions.remove'),
                  description: removeOnSaveNote(),
                }));
              if (confirmed)
                onChange(
                  mappings.filter((_, itemIndex) => itemIndex !== index),
                );
            }}
          >
            <Trash className="size-4" />
          </Button>
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        disabled={disabled || mappings.length >= 50}
        onClick={() =>
          onChange([
            ...mappings,
            withDraftKey({
              target_path: '',
              kind: 'source',
              source_path: '',
            }),
          ])
        }
      >
        <Plus className="size-4" /> {t('mapping.add')}
      </Button>
      {confirmDeleteDialog}
    </div>
  );
}

function LiteralInput({
  value,
  disabled,
  onChange,
}: {
  value: WebhookPayloadMapping['literal'];
  disabled: boolean;
  onChange: (value: string | number | boolean | null) => void;
}) {
  const kind =
    value === null
      ? 'null'
      : typeof value === 'number'
        ? 'number'
        : typeof value === 'boolean'
          ? 'boolean'
          : 'string';
  const { t } = useTranslation('webhooks');
  return (
    <div className="flex gap-2">
      <Select
        value={kind}
        disabled={disabled}
        onValueChange={(next) => {
          if (next === 'null') onChange(null);
          else if (next === 'number') onChange(0);
          else if (next === 'boolean') onChange(false);
          else onChange('');
        }}
      >
        <SelectTrigger className="w-28">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="string">{t('mapping.types.string')}</SelectItem>
          <SelectItem value="number">{t('mapping.types.number')}</SelectItem>
          <SelectItem value="boolean">{t('mapping.types.boolean')}</SelectItem>
          <SelectItem value="null">{t('mapping.types.null')}</SelectItem>
        </SelectContent>
      </Select>
      {kind === 'boolean' ? (
        <Select
          value={String(value)}
          disabled={disabled}
          onValueChange={(next) => onChange(next === 'true')}
        >
          <SelectTrigger className="flex-1">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="false">false</SelectItem>
            <SelectItem value="true">true</SelectItem>
          </SelectContent>
        </Select>
      ) : (
        <Input
          placeholder={kind === 'null' ? 'null' : t('mapping.literalValue')}
          type={kind === 'number' ? 'number' : 'text'}
          value={kind === 'null' ? 'null' : String(value ?? '')}
          disabled={disabled || kind === 'null'}
          onChange={(event) =>
            onChange(
              kind === 'number'
                ? Number.isFinite(Number(event.target.value))
                  ? Number(event.target.value)
                  : 0
                : event.target.value,
            )
          }
        />
      )}
    </div>
  );
}
