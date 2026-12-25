import { CalendarBlank, Plus, Trash as Trash2 } from '@phosphor-icons/react';
import { type ComponentProps, memo, useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { CalendarPicker } from '@/components/ui/calendar-picker';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useAsset, useInfiniteAssets } from '@/hooks/useAssets';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import { type ContentField } from '@/lib/api';
import {
  formatLongDate,
  formatLongDateTime,
  localDateString,
} from '@/lib/format';
import { onDemand } from '@/lib/onDemand';
import { cn } from '@/lib/utils';
import {
  EMPTY_RICH_TEXT,
  fieldDefaults,
  parseMaybeJSON,
  serializeJSON,
} from './document';
import { ReferenceFieldInput } from './ReferenceFieldInput';
import type { TipTapEditorVariant } from './TipTapEditor';

const loadTipTap = () =>
  import('./TipTapEditor').then((module) => module.TipTapEditor);

// The rich text editor is by far the largest part of the dashboard, so only
// content types with a rich text field download it.
const TipTapEditor = onDemand<
  ComponentProps<typeof import('./TipTapEditor').TipTapEditor>
>(loadTipTap, <Skeleton className="min-h-[420px] w-full" />);

/** Downloads the rich text editor ahead of a field that needs it. */
export function preloadRichText(fields: ContentField[]) {
  const needsRichText = (field: ContentField): boolean =>
    field.type === 'rich_text' ||
    (field.blocks ?? []).some((block) => block.fields.some(needsRichText));
  // A failed download is reported when the field is shown.
  if (fields.some(needsRichText)) loadTipTap().catch(() => undefined);
}

type RichTextOptions = {
  richTextVariant?: TipTapEditorVariant;
  onAIAssist?: () => void;
  onWordCountChange?: (words: number) => void;
  /** Where the toolbar renders instead of above the text; see TipTapEditor. */
  toolbarContainer?: HTMLElement | null;
};

type FieldInputProps = RichTextOptions & {
  field: ContentField;
  value: unknown;
  siteId: string;
  onChange: (value: unknown) => void;
  readOnly?: boolean;
};

function FieldInput({
  field,
  value,
  siteId,
  onChange,
  readOnly = false,
  richTextVariant,
  onAIAssist,
  onWordCountChange,
  toolbarContainer,
}: FieldInputProps) {
  const { t } = useTranslation('content');
  if (field.type === 'date' || field.type === 'datetime') {
    const isDatetime = field.type === 'datetime';
    const dateValue = typeof value === 'string' ? value : '';

    return (
      <Popover>
        <PopoverTrigger asChild>
          <Button
            variant="outline"
            className={cn(
              'w-full justify-start text-left font-normal',
              !dateValue && 'text-muted-foreground',
            )}
          >
            <CalendarBlank className="h-4 w-4" />
            {dateValue
              ? isDatetime
                ? formatLongDateTime(dateValue)
                : formatLongDate(dateValue)
              : isDatetime
                ? t('fields.selectDateTime')
                : t('fields.selectDate')}
          </Button>
        </PopoverTrigger>
        <PopoverContent className="w-auto p-0" align="start">
          <CalendarPicker
            mode="single"
            selected={dateValue ? new Date(dateValue) : undefined}
            onSelect={(date) => {
              if (date) {
                if (isDatetime && dateValue) {
                  const existing = new Date(dateValue);
                  date.setHours(existing.getHours(), existing.getMinutes());
                  onChange(date.toISOString().slice(0, 16));
                } else if (isDatetime) {
                  const now = new Date();
                  date.setHours(now.getHours(), now.getMinutes());
                  onChange(date.toISOString().slice(0, 16));
                } else {
                  onChange(localDateString(date));
                }
              } else {
                onChange('');
              }
            }}
            autoFocus
          />
          {isDatetime && dateValue && (
            <div className="border-t px-3 py-3">
              <Label className="text-xs text-muted-foreground">
                {t('fields.time')}
              </Label>
              <div className="flex items-center gap-2 mt-1">
                <Select
                  value={dateValue.slice(11, 13)}
                  onValueChange={(h) => {
                    const date = new Date(dateValue);
                    date.setHours(Number(h));
                    onChange(date.toISOString().slice(0, 16));
                  }}
                >
                  <SelectTrigger className="w-16">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className="h-48">
                    {Array.from({ length: 24 }, (_, i) =>
                      i.toString().padStart(2, '0'),
                    ).map((h) => (
                      <SelectItem key={h} value={h}>
                        {h}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <span>:</span>
                <Select
                  value={dateValue.slice(14, 16)}
                  onValueChange={(m) => {
                    const date = new Date(dateValue);
                    date.setMinutes(Number(m));
                    onChange(date.toISOString().slice(0, 16));
                  }}
                >
                  <SelectTrigger className="w-16">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className="h-48">
                    {Array.from({ length: 60 }, (_, i) =>
                      i.toString().padStart(2, '0'),
                    ).map((m) => (
                      <SelectItem key={m} value={m}>
                        {m}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
          )}
        </PopoverContent>
      </Popover>
    );
  }

  if (field.type === 'text' || field.type === 'number') {
    const inputType = field.type === 'number' ? 'number' : 'text';
    return (
      <Input
        aria-label={field.label}
        type={inputType}
        min={field.type === 'number' ? field.min : undefined}
        max={field.type === 'number' ? field.max : undefined}
        value={
          typeof value === 'string' || typeof value === 'number'
            ? String(value)
            : ''
        }
        onChange={(event) => {
          if (field.type !== 'number') {
            onChange(event.target.value);
            return;
          }
          // A cleared number is no value, not zero, so min and required
          // rules report it correctly.
          onChange(
            event.target.value === '' ? null : Number(event.target.value),
          );
        }}
      />
    );
  }

  if (field.type === 'textarea') {
    return (
      <Textarea
        aria-label={field.label}
        value={typeof value === 'string' ? value : ''}
        onChange={(event) => onChange(event.target.value)}
        rows={4}
      />
    );
  }

  if (field.type === 'rich_text') {
    return (
      <TipTapEditor
        ariaLabel={field.label}
        siteId={siteId}
        content={
          value && typeof value === 'object' && !Array.isArray(value)
            ? (value as Record<string, unknown>)
            : EMPTY_RICH_TEXT
        }
        onChange={onChange as (value: Record<string, unknown>) => void}
        readOnly={readOnly}
        variant={richTextVariant}
        onAIAssist={onAIAssist}
        onWordCountChange={onWordCountChange}
        toolbarContainer={toolbarContainer}
      />
    );
  }

  if (field.type === 'boolean') {
    return (
      <div className="flex items-center gap-3 rounded-lg border border-border/70 px-3 py-2">
        <Switch
          checked={Boolean(value)}
          onCheckedChange={onChange as (checked: boolean) => void}
        />
        <span className="text-sm text-muted-foreground">
          {value ? t('fields.enabled') : t('fields.disabled')}
        </span>
      </div>
    );
  }

  if (field.type === 'select') {
    return (
      <Select
        value={typeof value === 'string' ? value : ''}
        onValueChange={(nextValue) => onChange(nextValue)}
      >
        <SelectTrigger aria-label={field.label}>
          <SelectValue placeholder={t('fields.selectOption')} />
        </SelectTrigger>
        <SelectContent>
          {(field.options || []).map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );
  }

  if (field.type === 'json') {
    return (
      <Textarea
        aria-label={field.label}
        value={serializeJSON(value)}
        onChange={(event) => {
          try {
            onChange(parseMaybeJSON(event.target.value));
          } catch {
            onChange(event.target.value);
          }
        }}
        rows={10}
        className="font-mono text-xs"
      />
    );
  }

  if (field.type === 'media') {
    return (
      <MediaSelect
        field={field}
        siteId={siteId}
        value={typeof value === 'string' ? value : ''}
        onChange={onChange}
      />
    );
  }

  if (field.type === 'reference') {
    return (
      <ReferenceFieldInput field={field} value={value} onChange={onChange} />
    );
  }
  return null;
}

type BlockListInputProps = {
  field: ContentField;
  value: unknown;
  siteId: string;
  onChange: (value: unknown) => void;
  disabled?: boolean;
};

type BlockListItem = Record<string, unknown> & {
  id?: string;
  _blockType?: string;
};

type ContentFieldEditorProps = RichTextOptions & {
  field: ContentField;
  value: unknown;
  siteId: string;
  onFieldChange: (fieldKey: string, value: unknown) => void;
  disabled?: boolean;
};

export const ContentFieldEditor = memo(function ContentFieldEditor({
  field,
  value,
  siteId,
  onFieldChange,
  disabled = false,
  richTextVariant,
  onAIAssist,
  onWordCountChange,
  toolbarContainer,
}: ContentFieldEditorProps) {
  const handleChange = useCallback(
    (nextValue: unknown) => onFieldChange(field.key, nextValue),
    [field.key, onFieldChange],
  );

  return (
    // Fieldsets default to min-width: min-content; reset it so wide children
    // (the editor toolbar, tables) scroll instead of stretching the page.
    <fieldset disabled={disabled} aria-disabled={disabled} className="min-w-0">
      {field.type === 'block_list' ? (
        <BlockListInput
          field={field}
          value={value}
          siteId={siteId}
          onChange={handleChange}
          disabled={disabled}
        />
      ) : (
        <FieldInput
          field={field}
          value={value}
          siteId={siteId}
          onChange={handleChange}
          readOnly={disabled}
          richTextVariant={richTextVariant}
          onAIAssist={onAIAssist}
          onWordCountChange={onWordCountChange}
          toolbarContainer={toolbarContainer}
        />
      )}
    </fieldset>
  );
});

function BlockListInput({
  field,
  value,
  siteId,
  onChange,
  disabled = false,
}: BlockListInputProps) {
  const { t } = useTranslation(['content', 'common']);
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const items: BlockListItem[] = Array.isArray(value)
    ? value.map((item) =>
        item && typeof item === 'object' && !Array.isArray(item)
          ? ({ ...(item as Record<string, unknown>) } as BlockListItem)
          : { _blockType: '' },
      )
    : [];

  const updateItems = (nextItems: BlockListItem[]) => {
    onChange(nextItems);
  };

  const getBlock = (blockType: string | undefined) =>
    (field.blocks || []).find((block) => block.key === blockType);

  return (
    <div className="space-y-4 rounded-lg border border-border/70 p-4">
      <div className="flex items-center justify-between">
        <div className="text-sm text-muted-foreground">
          {t('fields.blocksHint')}
        </div>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() =>
            updateItems([
              ...items,
              {
                ...fieldDefaults(field.blocks?.[0]?.fields || []),
                id: crypto.randomUUID(),
                _blockType: field.blocks?.[0]?.key || '',
              },
            ])
          }
        >
          <Plus className="h-4 w-4" />
          {t('fields.addBlock')}
        </Button>
      </div>

      {items.map((item, itemIndex) => {
        const blockItem: BlockListItem = item;
        const currentBlock = getBlock(
          blockItem._blockType as string | undefined,
        );

        return (
          <div
            key={String(blockItem.id || itemIndex)}
            className="space-y-4 rounded-lg border border-border/70 bg-muted/20 p-4"
          >
            <div className="flex items-center justify-between gap-4">
              <Select
                value={String(blockItem._blockType || '')}
                onValueChange={(nextValue) => {
                  const nextItems = [...items];
                  nextItems[itemIndex] = {
                    ...fieldDefaults(getBlock(nextValue)?.fields || []),
                    id: blockItem.id || crypto.randomUUID(),
                    _blockType: nextValue,
                  };
                  updateItems(nextItems);
                }}
              >
                <SelectTrigger
                  aria-label={t('fields.blockType', { field: field.label })}
                  className="w-full"
                >
                  <SelectValue placeholder={t('fields.chooseBlockType')} />
                </SelectTrigger>
                <SelectContent>
                  {(field.blocks || []).map((block) => (
                    <SelectItem key={block.key} value={block.key}>
                      {block.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t('fields.removeBlock')}
                onClick={async () => {
                  const confirmed = await confirmDelete({
                    title: currentBlock
                      ? t('fields.removeNamedBlockTitle', {
                          name: currentBlock.label,
                        })
                      : t('fields.removeBlockTitle'),
                    description: removeOnSaveNote(),
                    confirmLabel: t('common:actions.remove'),
                  });
                  if (!confirmed) return;
                  updateItems(
                    items.filter(
                      (_, currentIndex) => currentIndex !== itemIndex,
                    ),
                  );
                }}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            </div>

            {currentBlock && (
              <div className="space-y-4">
                {currentBlock.fields.map((nestedField) => (
                  <div key={nestedField.key} className="space-y-2">
                    <Label>{nestedField.label}</Label>
                    {nestedField.type === 'block_list' ? null : (
                      <FieldInput
                        field={nestedField}
                        value={blockItem[nestedField.key]}
                        siteId={siteId}
                        onChange={(nextValue) => {
                          const nextItems = [...items];
                          nextItems[itemIndex] = {
                            ...blockItem,
                            [nestedField.key]: nextValue,
                          };
                          updateItems(nextItems);
                        }}
                        readOnly={disabled}
                      />
                    )}
                    {nestedField.help_text && (
                      <p className="text-xs text-muted-foreground">
                        {nestedField.help_text}
                      </p>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>
        );
      })}
      {confirmDeleteDialog}
    </div>
  );
}

function MediaSelect({
  field,
  siteId,
  value,
  onChange,
}: {
  field: ContentField;
  siteId: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation('content');
  const [open, setOpen] = useState(false);
  const { data: selected } = useAsset(siteId, value, {
    enabled: Boolean(value),
  });
  const {
    data,
    hasNextPage,
    fetchNextPage,
    isFetchingNextPage,
    isError,
    refetch,
  } = useInfiniteAssets({ siteId }, { enabled: open, pageSize: 100 });
  const options = [
    ...new Map(
      [
        ...(selected ? [selected] : []),
        ...(data?.pages.flatMap((page) => page.items) ?? []),
      ].map((asset) => [asset.id, asset]),
    ).values(),
  ];
  return (
    <Select
      value={value || 'none'}
      onOpenChange={setOpen}
      onValueChange={(next) => onChange(next === 'none' ? '' : next)}
    >
      <SelectTrigger aria-label={field.label}>
        <SelectValue placeholder={t('fields.selectAsset')} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="none">{t('fields.none')}</SelectItem>
        {options.map((asset) => (
          <SelectItem key={asset.id} value={asset.id}>
            {asset.filename}
          </SelectItem>
        ))}
        {hasNextPage && (
          <Button
            type="button"
            variant="ghost"
            disabled={isFetchingNextPage}
            onClick={() => void fetchNextPage()}
          >
            {isFetchingNextPage
              ? t('fields.loadingMore')
              : t('fields.loadMoreAssets')}
          </Button>
        )}
        {isError && (
          <Button type="button" variant="ghost" onClick={() => void refetch()}>
            {t('fields.retryAssets')}
          </Button>
        )}
      </SelectContent>
    </Select>
  );
}
