import {
  ArrowDown,
  ArrowUp,
  Article,
  BracketsCurly,
  CalendarBlank,
  CalendarDots,
  CaretDown,
  Copy,
  Hash,
  type Icon,
  Image,
  LinkSimple,
  ListBullets,
  Plus,
  Stack,
  TextAlignLeft,
  TextT,
  ToggleLeft,
  Trash,
} from '@phosphor-icons/react';
import {
  type ComponentProps,
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useMemo,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { RowAction, RowMenuButton } from '@/components/ui/row-action';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import type { ContentBlock, ContentField } from '@/lib/api';
import { getDraftKey } from '@/lib/draftKey';
import { dedupeKey, slugifyKey } from '@/lib/machineKey';
import { cn } from '@/lib/utils';
import {
  canHoldMultiple,
  copyField,
  FIELD_TYPES,
  type FieldType,
  fieldHasRuleSettings,
  fieldHasRules,
  fieldTypeInfo,
  type ItemErrors,
  newBlock,
  newField,
  newOption,
  TEXT_RULE_TYPES,
  withFieldType,
} from './contentTypeDraft';

const FIELD_TYPE_ICONS: Record<FieldType, Icon> = {
  text: TextT,
  textarea: TextAlignLeft,
  rich_text: Article,
  number: Hash,
  boolean: ToggleLeft,
  date: CalendarBlank,
  datetime: CalendarDots,
  select: ListBullets,
  media: Image,
  reference: LinkSimple,
  block_list: Stack,
  json: BracketsCurly,
};

const NO_DEFAULT = 'none';

type FieldBuilderContextValue = {
  isOpen: (draftKey: string) => boolean;
  toggle: (draftKey: string) => void;
  open: (draftKey: string) => void;
  /** Whether a key still follows its label as the label is typed. */
  followsLabel: (draftKey: string) => boolean;
  setFollowsLabel: (draftKey: string, follows: boolean) => void;
  /** Whether the field was in the schema when the page loaded. */
  isSaved: (draftKey: string) => boolean;
  errors: Record<string, ItemErrors>;
  /** Key of the top-level field entries take their title from. */
  titleFieldKey: string;
  /** Whether a top-level field may hold one value for every language. */
  canShare: (field: ContentField) => boolean;
  contentTypes: { key: string; name: string }[];
  readOnly: boolean;
  confirmRemoval: (subject: string, isBlank: boolean) => Promise<boolean>;
};

const FieldBuilderContext = createContext<FieldBuilderContextValue | null>(
  null,
);

function useFieldBuilder() {
  const context = useContext(FieldBuilderContext);
  if (!context) {
    throw new Error('FieldList must be rendered inside FieldBuilderProvider');
  }
  return context;
}

/**
 * Which rows are open and which keys follow their labels. The page owns it so
 * it can open every row with a problem after a failed save.
 */
export function useFieldBuilderState() {
  const [openKeys, setOpenKeys] = useState<Set<string>>(() => new Set());
  const [labelKeys, setLabelKeys] = useState<Set<string>>(() => new Set());

  const isOpen = useCallback(
    (draftKey: string) => openKeys.has(draftKey),
    [openKeys],
  );
  const setOpen = useCallback((draftKeys: string[], value: boolean) => {
    setOpenKeys((current) => {
      const next = new Set(current);
      for (const key of draftKeys) {
        if (value) next.add(key);
        else next.delete(key);
      }
      return next;
    });
  }, []);
  const toggle = useCallback(
    (draftKey: string) =>
      setOpenKeys((current) => {
        const next = new Set(current);
        if (next.has(draftKey)) next.delete(draftKey);
        else next.add(draftKey);
        return next;
      }),
    [],
  );
  const followsLabel = useCallback(
    (draftKey: string) => labelKeys.has(draftKey),
    [labelKeys],
  );
  const setFollowsLabel = useCallback((draftKey: string, follows: boolean) => {
    setLabelKeys((current) => {
      if (current.has(draftKey) === follows) return current;
      const next = new Set(current);
      if (follows) next.add(draftKey);
      else next.delete(draftKey);
      return next;
    });
  }, []);

  return {
    isOpen,
    anyOpen: openKeys.size > 0,
    setOpen,
    closeAll: () => setOpenKeys(new Set()),
    toggle,
    followsLabel,
    setFollowsLabel,
  };
}

export function FieldBuilderProvider({
  value,
  children,
}: {
  value: FieldBuilderContextValue;
  children: ReactNode;
}) {
  return (
    <FieldBuilderContext.Provider value={value}>
      {children}
    </FieldBuilderContext.Provider>
  );
}

export function FieldTypeIcon({
  type,
  className,
}: {
  type: FieldType;
  className?: string;
}) {
  const TypeIcon = FIELD_TYPE_ICONS[type] ?? TextT;
  return <TypeIcon aria-hidden="true" className={className} />;
}

function inputId(item: object, part: string) {
  return `ct-${getDraftKey(item)}-${part}`;
}

/** Focuses an input once the row that holds it has rendered. */
function focusSoon(id: string) {
  requestAnimationFrame(() => document.getElementById(id)?.focus());
}

/**
 * The fields of a content type, or of one block in a block list. Each field is
 * a row that opens in place to edit it.
 */
export function FieldList({
  fields,
  onChange,
  nested = false,
}: {
  fields: ContentField[];
  onChange: (fields: ContentField[]) => void;
  nested?: boolean;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);

  const changeField = (index: number, next: ContentField) => {
    const previous = fields[index];
    let field = next;
    if (
      next.label !== previous.label &&
      builder.followsLabel(getDraftKey(previous))
    ) {
      const taken = new Set(
        fields.filter((_, i) => i !== index).map((item) => item.key),
      );
      field = { ...next, key: dedupeKey(slugifyKey(next.label), taken) };
    }
    onChange(fields.map((item, i) => (i === index ? field : item)));
  };

  const moveField = (index: number, direction: -1 | 1) => {
    const target = index + direction;
    if (target < 0 || target >= fields.length) return;
    const next = [...fields];
    [next[index], next[target]] = [next[target], next[index]];
    onChange(next);
  };

  const duplicateField = (index: number) => {
    const source = fields[index];
    const copy = copyField(source);
    copy.label = source.label
      ? t('builder.copyOf', { name: source.label })
      : '';
    copy.key = dedupeKey(
      source.key || 'field',
      new Set(fields.map((item) => item.key)),
    );
    const next = [...fields];
    next.splice(index + 1, 0, copy);
    onChange(next);
    builder.open(getDraftKey(copy));
    focusSoon(inputId(copy, 'label'));
  };

  const removeField = async (index: number) => {
    const field = fields[index];
    const confirmed = await builder.confirmRemoval(
      field.label
        ? t('builder.subjects.field', { label: field.label })
        : t('builder.subjects.fieldUnnamed'),
      !field.label && !field.key,
    );
    if (confirmed) onChange(fields.filter((_, i) => i !== index));
  };

  const addField = () => {
    const field = newField();
    builder.setFollowsLabel(getDraftKey(field), true);
    builder.open(getDraftKey(field));
    onChange([...fields, field]);
    focusSoon(inputId(field, 'label'));
  };

  return (
    <div className={cn(nested && 'space-y-2')}>
      {fields.length > 0 ? (
        <ol
          className={cn(
            'divide-y divide-border',
            nested && 'rounded-lg border border-border',
          )}
        >
          {fields.map((field, index) => (
            <FieldRow
              key={getDraftKey(field)}
              field={field}
              index={index}
              count={fields.length}
              nested={nested}
              onChange={(next) => changeField(index, next)}
              onMove={(direction) => moveField(index, direction)}
              onDuplicate={() => duplicateField(index)}
              onRemove={() => void removeField(index)}
            />
          ))}
        </ol>
      ) : (
        nested && (
          <p className="rounded-lg border border-dashed border-border px-3 py-4 text-center text-sm text-muted-foreground">
            {t('builder.blockEmpty')}
          </p>
        )
      )}
      {!builder.readOnly && (
        <div
          className={cn(
            !nested && 'border-t border-border px-5 py-4 sm:px-6',
            !nested && fields.length === 0 && 'border-t-0',
          )}
        >
          <Button
            type="button"
            variant={nested ? 'ghost' : 'outline'}
            size="sm"
            onClick={addField}
          >
            <Plus />
            {nested ? t('builder.addToBlock') : t('builder.addField')}
          </Button>
        </div>
      )}
    </div>
  );
}

function FieldRow({
  field,
  index,
  count,
  nested,
  onChange,
  onMove,
  onDuplicate,
  onRemove,
}: {
  field: ContentField;
  index: number;
  count: number;
  nested: boolean;
  onChange: (field: ContentField) => void;
  onMove: (direction: -1 | 1) => void;
  onDuplicate: () => void;
  onRemove: () => void;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);
  const draftKey = getDraftKey(field);
  const open = builder.isOpen(draftKey);
  const errors = builder.errors[draftKey];
  const needsFixing = hasAnyError(builder, field);
  const label = field.label.trim();
  const typeInfo = fieldTypeInfo(field.type);
  const bodyId = inputId(field, 'body');
  const isTitle = !nested && field.key && field.key === builder.titleFieldKey;

  const update = (patch: Partial<ContentField>) =>
    onChange({ ...field, ...patch });

  return (
    <li data-testid="content-field-row">
      <div
        className={cn(
          'flex items-center gap-2 py-2',
          nested ? 'px-2.5' : 'px-4 sm:px-5',
        )}
      >
        <button
          type="button"
          aria-expanded={open}
          aria-controls={bodyId}
          onClick={() => builder.toggle(draftKey)}
          className="flex min-w-0 flex-1 items-center gap-3 rounded-md py-1 text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35"
        >
          <span
            className={cn(
              'flex shrink-0 items-center justify-center rounded-md border border-border bg-muted/60 text-muted-foreground',
              nested ? 'size-7' : 'size-8',
            )}
          >
            <FieldTypeIcon type={field.type} className="size-4" />
          </span>
          <span className="min-w-0 flex-1">
            <span className="flex min-w-0 items-center gap-2">
              <span
                className={cn(
                  'truncate text-sm font-medium',
                  !label && 'text-muted-foreground',
                )}
              >
                {label || t('builder.untitled')}
              </span>
              {isTitle && (
                <Badge variant="outline">{t('builder.entryTitle')}</Badge>
              )}
            </span>
            <span className="block truncate font-mono text-xs text-muted-foreground">
              {field.key || t('builder.noKey')}
            </span>
          </span>
          {needsFixing && !open ? (
            <span className="shrink-0 text-xs text-destructive">
              {t('builder.needsFixing')}
            </span>
          ) : (
            <span className="hidden shrink-0 text-xs text-muted-foreground sm:block">
              {[
                typeInfo.label,
                field.multiple && t('builder.multiple'),
                field.required && t('builder.required'),
                !nested &&
                  field.shared &&
                  builder.canShare(field) &&
                  t('fields.sharedSummary'),
              ]
                .filter(Boolean)
                .join(' · ')}
            </span>
          )}
          <CaretDown
            aria-hidden="true"
            className={cn(
              'size-4 shrink-0 text-muted-foreground transition-transform duration-150 ease-out motion-reduce:transition-none',
              open && 'rotate-180',
            )}
          />
        </button>
        {!builder.readOnly && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <RowMenuButton
                label={t('builder.actionsFor', {
                  name:
                    label || t('builder.fallbackName', { number: index + 1 }),
                })}
              />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                disabled={index === 0}
                onClick={() => onMove(-1)}
              >
                <ArrowUp />
                {t('builder.moveUp')}
              </DropdownMenuItem>
              <DropdownMenuItem
                disabled={index === count - 1}
                onClick={() => onMove(1)}
              >
                <ArrowDown />
                {t('builder.moveDown')}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={onDuplicate}>
                <Copy />
                {t('builder.duplicate')}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" onClick={onRemove}>
                <Trash />
                {t('builder.removeField')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      {open && (
        <fieldset
          id={bodyId}
          disabled={builder.readOnly}
          className={cn(
            'min-w-0 space-y-5 pb-5',
            nested ? 'px-2.5 pt-1' : 'px-4 pt-1 sm:pr-5 sm:pl-16',
          )}
        >
          <FieldBasics
            field={field}
            nested={nested}
            errors={errors}
            onChange={update}
          />
          {field.type === 'select' && (
            <OptionsEditor
              field={field}
              error={errors?.options}
              onChange={update}
            />
          )}
          {field.type === 'reference' && (
            <ReferenceTypesEditor field={field} onChange={update} />
          )}
          {field.type === 'block_list' && (
            <BlocksEditor
              field={field}
              error={errors?.blocks}
              onChange={update}
            />
          )}
          {fieldHasRuleSettings(field) && (
            <FieldRules field={field} error={errors?.rules} onChange={update} />
          )}
        </fieldset>
      )}
    </li>
  );
}

function hasAnyError(
  builder: FieldBuilderContextValue,
  field: ContentField,
): boolean {
  if (builder.errors[getDraftKey(field)]) return true;
  return (field.blocks || []).some(
    (block) =>
      builder.errors[getDraftKey(block)] ||
      (block.fields || []).some((item) => hasAnyError(builder, item)),
  );
}

function FieldBasics({
  field,
  nested,
  errors,
  onChange,
}: {
  field: ContentField;
  /** Inside a block, where block lists cannot nest. */
  nested: boolean;
  errors?: ItemErrors;
  onChange: (patch: Partial<ContentField>) => void;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);
  const draftKey = getDraftKey(field);
  const ids = {
    label: inputId(field, 'label'),
    key: inputId(field, 'key'),
    type: inputId(field, 'type'),
    help: inputId(field, 'help'),
    required: inputId(field, 'required'),
    multiple: inputId(field, 'multiple'),
    shared: inputId(field, 'shared'),
  };
  const keyHint = builder.isSaved(draftKey)
    ? t('builder.keyHintSaved')
    : t('builder.keyHintNew');
  const typeDescription = fieldTypeInfo(field.type).description;

  return (
    <>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field id={ids.label} label={t('builder.label')} error={errors?.label}>
          <Input
            id={ids.label}
            value={field.label}
            maxLength={120}
            placeholder={t('builder.labelPlaceholder')}
            onChange={(event) => onChange({ label: event.target.value })}
            aria-invalid={errors?.label ? true : undefined}
            aria-describedby={fieldDescribedBy(ids.label, false, errors?.label)}
          />
        </Field>
        <Field
          id={ids.key}
          label={t('builder.key')}
          hint={keyHint}
          error={errors?.key}
        >
          <Input
            id={ids.key}
            value={field.key}
            className="font-mono text-sm"
            placeholder="hero_image"
            onChange={(event) => {
              builder.setFollowsLabel(draftKey, false);
              onChange({ key: event.target.value });
            }}
            aria-invalid={errors?.key ? true : undefined}
            aria-describedby={fieldDescribedBy(ids.key, true, errors?.key)}
          />
        </Field>
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <Field id={ids.type} label={t('builder.type')} hint={typeDescription}>
          <Select
            value={field.type}
            disabled={builder.readOnly}
            onValueChange={(value) =>
              onChange(withFieldType(field, value as FieldType))
            }
          >
            <SelectTrigger
              id={ids.type}
              className="w-full"
              aria-describedby={fieldDescribedBy(ids.type, true)}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {FIELD_TYPES.filter(
                (type) => !(nested && type.value === 'block_list'),
              ).map((type) => (
                <SelectItem key={type.value} value={type.value}>
                  <FieldTypeIcon type={type.value} />
                  {type.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field
          id={ids.help}
          label={t('builder.help')}
          hint={t('builder.helpHint')}
        >
          <Input
            id={ids.help}
            value={field.help_text || ''}
            maxLength={500}
            placeholder={t('builder.optional')}
            onChange={(event) =>
              onChange({ help_text: event.target.value || undefined })
            }
            aria-describedby={fieldDescribedBy(ids.help, true)}
          />
        </Field>
      </div>

      <div className="flex flex-wrap gap-x-8 gap-y-4">
        <SwitchOption
          id={ids.required}
          label={t('builder.required')}
          description={t('builder.requiredHint')}
          checked={Boolean(field.required)}
          onCheckedChange={(checked) => onChange({ required: checked })}
        />
        {canHoldMultiple(field) && (
          <SwitchOption
            id={ids.multiple}
            label={t('builder.multipleValues')}
            description={t('builder.multipleHint')}
            checked={Boolean(field.multiple)}
            // A single default does not fit a list, and the other way round.
            onCheckedChange={(checked) =>
              onChange({ multiple: checked, default_value: undefined })
            }
          />
        )}
        {/* Blocks hold per-language text, so only top-level fields share. */}
        {!nested && builder.canShare(field) && (
          <SwitchOption
            id={ids.shared}
            label={t('fields.shared')}
            description={t('fields.sharedHint')}
            checked={Boolean(field.shared)}
            onCheckedChange={(checked) =>
              onChange({ shared: checked || undefined })
            }
          />
        )}
      </div>
    </>
  );
}

function SwitchOption({
  id,
  label,
  description,
  checked,
  onCheckedChange,
}: {
  id: string;
  label: string;
  description: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  const builder = useFieldBuilder();
  return (
    <div className="flex items-start gap-3">
      <Switch
        id={id}
        checked={checked}
        disabled={builder.readOnly}
        onCheckedChange={onCheckedChange}
        aria-describedby={`${id}-hint`}
        className="mt-0.5"
      />
      <div className="space-y-0.5">
        <Label htmlFor={id}>{label}</Label>
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {description}
        </p>
      </div>
    </div>
  );
}

/**
 * A select default must name one of the options. Returns the default to keep
 * once the options change; a default that is not a single value is left as
 * the API set it.
 */
function selectDefaultFor(
  defaultValue: ContentField['default_value'],
  options: NonNullable<ContentField['options']>,
): ContentField['default_value'] {
  if (typeof defaultValue !== 'string') return defaultValue;
  if (defaultValue === '') return undefined;
  return options.some((option) => option.value === defaultValue)
    ? defaultValue
    : undefined;
}

function OptionsEditor({
  field,
  error,
  onChange,
}: {
  field: ContentField;
  error?: string;
  onChange: (patch: Partial<ContentField>) => void;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);
  const options = field.options || [];
  const errorId = inputId(field, 'options-error');

  const updateOption = (
    index: number,
    patch: { label?: string; value?: string },
  ) => {
    const previous = options[index];
    let nextPatch = patch;
    if (
      patch.label !== undefined &&
      builder.followsLabel(getDraftKey(previous))
    ) {
      const taken = new Set(
        options.filter((_, i) => i !== index).map((option) => option.value),
      );
      nextPatch = {
        ...patch,
        value: dedupeKey(slugifyKey(patch.label), taken),
      };
    }
    const next = [...options];
    next[index] = { ...previous, ...nextPatch };
    // Renaming the default option's value carries the default with it.
    const defaultValue =
      nextPatch.value !== undefined && field.default_value === previous.value
        ? nextPatch.value
        : field.default_value;
    onChange({
      options: next,
      default_value: selectDefaultFor(defaultValue, next),
    });
  };

  const removeOption = async (index: number) => {
    const option = options[index];
    const confirmed = await builder.confirmRemoval(
      option.label
        ? t('builder.subjects.option', { label: option.label })
        : t('builder.subjects.optionUnnamed'),
      !option.label && !option.value,
    );
    if (!confirmed) return;
    const next = options.filter((_, i) => i !== index);
    onChange({
      options: next,
      default_value: selectDefaultFor(field.default_value, next),
    });
  };

  const addOption = () => {
    const option = newOption();
    builder.setFollowsLabel(getDraftKey(option), true);
    onChange({ options: [...options, option] });
    focusSoon(inputId(option, 'label'));
  };

  return (
    <fieldset
      className="min-w-0 space-y-2"
      aria-describedby={error ? errorId : undefined}
    >
      <legend className="mb-2 text-sm font-medium leading-5">
        {t('builder.options')}
      </legend>
      {options.length > 0 && (
        <ul className="space-y-2">
          {options.map((option, index) => (
            <li key={getDraftKey(option)} className="flex items-center gap-2">
              <Input
                id={inputId(option, 'label')}
                aria-label={t('builder.optionLabel', { number: index + 1 })}
                value={option.label}
                placeholder={t('builder.label')}
                onChange={(event) =>
                  updateOption(index, { label: event.target.value })
                }
              />
              <Input
                aria-label={t('builder.optionValue', { number: index + 1 })}
                value={option.value}
                className="font-mono text-sm sm:w-48 sm:shrink-0"
                placeholder={t('builder.valuePlaceholder')}
                onChange={(event) => {
                  builder.setFollowsLabel(getDraftKey(option), false);
                  updateOption(index, { value: event.target.value });
                }}
              />
              {!builder.readOnly && (
                <RowAction
                  label={t('builder.removeOption')}
                  destructive
                  onClick={() => void removeOption(index)}
                >
                  <Trash />
                </RowAction>
              )}
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p id={errorId} className="text-xs text-destructive">
          {error}
        </p>
      )}
      {!builder.readOnly && (
        <Button type="button" variant="ghost" size="sm" onClick={addOption}>
          <Plus />
          {t('builder.addOption')}
        </Button>
      )}
    </fieldset>
  );
}

function ReferenceTypesEditor({
  field,
  onChange,
}: {
  field: ContentField;
  onChange: (patch: Partial<ContentField>) => void;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);
  const selected = field.allowed_types || [];
  const hintId = inputId(field, 'allowed-hint');
  // Keys of types that no longer exist stay listed, so saving keeps them.
  const choices = useMemo(() => {
    const known = new Set(builder.contentTypes.map((type) => type.key));
    return [
      ...builder.contentTypes,
      ...selected
        .filter((key) => !known.has(key))
        .map((key) => ({ key, name: key })),
    ];
  }, [builder.contentTypes, selected]);

  const toggle = (key: string, checked: boolean) =>
    onChange({
      allowed_types: checked
        ? [...selected, key]
        : selected.filter((item) => item !== key),
    });

  return (
    <fieldset className="min-w-0 space-y-2" aria-describedby={hintId}>
      <legend className="mb-2 text-sm font-medium leading-5">
        {t('builder.canLinkTo')}
      </legend>
      {choices.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {choices.map((type) => {
            const id = inputId(field, `allowed-${type.key}`);
            return (
              <label
                key={type.key}
                htmlFor={id}
                className="inline-flex cursor-pointer items-center gap-2 rounded-lg border border-border px-2.5 py-1.5 text-sm has-[:disabled]:cursor-default"
              >
                <Checkbox
                  id={id}
                  checked={selected.includes(type.key)}
                  disabled={builder.readOnly}
                  onCheckedChange={(checked) =>
                    toggle(type.key, checked === true)
                  }
                />
                {type.name}
              </label>
            );
          })}
        </div>
      )}
      <p id={hintId} className="text-xs text-muted-foreground">
        {t('builder.anyTypeHint')}
      </p>
    </fieldset>
  );
}

function BlocksEditor({
  field,
  error,
  onChange,
}: {
  field: ContentField;
  error?: string;
  onChange: (patch: Partial<ContentField>) => void;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);
  const blocks = field.blocks || [];
  const errorId = inputId(field, 'blocks-error');

  const updateBlock = (index: number, patch: Partial<ContentBlock>) => {
    const previous = blocks[index];
    let nextPatch = patch;
    if (
      patch.label !== undefined &&
      builder.followsLabel(getDraftKey(previous))
    ) {
      const taken = new Set(
        blocks.filter((_, i) => i !== index).map((block) => block.key),
      );
      nextPatch = { ...patch, key: dedupeKey(slugifyKey(patch.label), taken) };
    }
    const next = [...blocks];
    next[index] = { ...previous, ...nextPatch };
    onChange({ blocks: next });
  };

  const removeBlock = async (index: number) => {
    const block = blocks[index];
    const confirmed = await builder.confirmRemoval(
      block.label
        ? t('builder.subjects.block', { label: block.label })
        : t('builder.subjects.blockUnnamed'),
      !block.label && !block.key && !(block.fields || []).length,
    );
    if (confirmed) onChange({ blocks: blocks.filter((_, i) => i !== index) });
  };

  const addBlock = () => {
    const block = newBlock();
    builder.setFollowsLabel(getDraftKey(block), true);
    onChange({ blocks: [...blocks, block] });
    focusSoon(inputId(block, 'label'));
  };

  return (
    <fieldset
      className="min-w-0 space-y-3"
      aria-describedby={error ? errorId : undefined}
    >
      <legend className="mb-1 text-sm font-medium leading-5">
        {t('builder.blocks')}
      </legend>
      <p className="text-xs text-muted-foreground">{t('builder.blocksHint')}</p>
      {blocks.map((block, index) => {
        const blockErrors = builder.errors[getDraftKey(block)];
        const labelId = inputId(block, 'label');
        const keyId = inputId(block, 'key');
        return (
          <div
            key={getDraftKey(block)}
            className="space-y-3 border-l-2 border-border pl-4"
          >
            <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] sm:items-start">
              <Field
                id={labelId}
                label={t('builder.blockLabel')}
                error={blockErrors?.label}
              >
                <Input
                  id={labelId}
                  value={block.label}
                  placeholder={t('builder.blockLabelPlaceholder')}
                  onChange={(event) =>
                    updateBlock(index, { label: event.target.value })
                  }
                  aria-invalid={blockErrors?.label ? true : undefined}
                  aria-describedby={fieldDescribedBy(
                    labelId,
                    false,
                    blockErrors?.label,
                  )}
                />
              </Field>
              <Field
                id={keyId}
                label={t('builder.blockKey')}
                error={blockErrors?.key}
              >
                <Input
                  id={keyId}
                  value={block.key}
                  className="font-mono text-sm"
                  placeholder={t('builder.blockKeyPlaceholder')}
                  onChange={(event) => {
                    builder.setFollowsLabel(getDraftKey(block), false);
                    updateBlock(index, { key: event.target.value });
                  }}
                  aria-invalid={blockErrors?.key ? true : undefined}
                  aria-describedby={fieldDescribedBy(
                    keyId,
                    false,
                    blockErrors?.key,
                  )}
                />
              </Field>
              {!builder.readOnly && (
                <RowAction
                  label={t('builder.removeBlock')}
                  destructive
                  className="sm:mt-7"
                  onClick={() => void removeBlock(index)}
                >
                  <Trash />
                </RowAction>
              )}
            </div>
            <FieldList
              nested
              fields={block.fields || []}
              onChange={(fields) => updateBlock(index, { fields })}
            />
          </div>
        );
      })}
      {error && (
        <p id={errorId} className="text-xs text-destructive">
          {error}
        </p>
      )}
      {!builder.readOnly && (
        <Button type="button" variant="ghost" size="sm" onClick={addBlock}>
          <Plus />
          {t('builder.addBlock')}
        </Button>
      )}
    </fieldset>
  );
}

/** Empty input clears the rule; anything else is sent as a number. */
function parseRuleNumber(raw: string): number | undefined {
  if (raw.trim() === '') return undefined;
  const parsed = Number(raw);
  return Number.isFinite(parsed) ? parsed : undefined;
}

/** Length rules are whole numbers on the server; a fraction is dropped. */
function parseRuleLength(raw: string): number | undefined {
  const parsed = parseRuleNumber(raw);
  return parsed === undefined ? undefined : Math.trunc(parsed);
}

function RuleInput({
  id,
  label,
  ...props
}: { id: string; label: string } & ComponentProps<typeof Input>) {
  return (
    <Field id={id} label={label}>
      <Input id={id} {...props} />
    </Field>
  );
}

/**
 * The constraints and default that fit the field type, folded away until
 * asked for. The server is the authority on every rule; this only edits the
 * definition.
 */
function FieldRules({
  field,
  error,
  onChange,
}: {
  field: ContentField;
  error?: string;
  onChange: (patch: Partial<ContentField>) => void;
}) {
  const builder = useFieldBuilder();
  const { t } = useTranslation(['contentTypes', 'common']);
  const hasRules = fieldHasRules({ ...field, help_text: undefined });
  // Fields that already carry rules open with them visible.
  const [open, setOpen] = useState(() => hasRules || Boolean(error));
  const isText = TEXT_RULE_TYPES.includes(field.type);
  // An array field's default would be an array; that is set through the API.
  const canSetDefault = !field.multiple;
  const id = (part: string) => inputId(field, `rule-${part}`);
  const bodyId = id('body');
  // Read-only, the disabled fieldset would also disable the toggle, so the
  // rules show when there are any.
  const showBody = builder.readOnly ? hasRules : open || Boolean(error);
  if (builder.readOnly && !hasRules) return null;

  return (
    <div className="space-y-4">
      {builder.readOnly ? (
        <p className="text-sm font-medium">{t('builder.rules')}</p>
      ) : (
        <button
          type="button"
          aria-expanded={showBody}
          aria-controls={bodyId}
          onClick={() => setOpen((value) => !value)}
          className="flex items-center gap-1.5 rounded-md text-sm font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/35"
        >
          {t('builder.rules')}
          <CaretDown
            aria-hidden="true"
            className={cn(
              'size-3.5 transition-transform duration-150 ease-out motion-reduce:transition-none',
              showBody && 'rotate-180',
            )}
          />
        </button>
      )}

      {showBody && (
        <div id={bodyId} className="space-y-4">
          {isText && (
            <div className="grid gap-4 sm:grid-cols-4">
              <RuleInput
                id={id('min-length')}
                label={t('builder.minLength')}
                type="number"
                min={0}
                step={1}
                value={field.min_length ?? ''}
                onChange={(event) =>
                  onChange({ min_length: parseRuleLength(event.target.value) })
                }
              />
              <RuleInput
                id={id('max-length')}
                label={t('builder.maxLength')}
                type="number"
                min={1}
                step={1}
                value={field.max_length ?? ''}
                onChange={(event) =>
                  onChange({ max_length: parseRuleLength(event.target.value) })
                }
              />
              <div className="sm:col-span-2">
                <RuleInput
                  id={id('pattern')}
                  label={t('builder.pattern')}
                  value={field.pattern || ''}
                  maxLength={500}
                  className="font-mono text-sm"
                  placeholder="^[A-Z0-9-]+$"
                  onChange={(event) =>
                    onChange({ pattern: event.target.value || undefined })
                  }
                />
              </div>
            </div>
          )}

          {field.type === 'number' && (
            <div className="grid gap-4 sm:grid-cols-3">
              <RuleInput
                id={id('min')}
                label={t('builder.minValue')}
                type="number"
                value={field.min ?? ''}
                onChange={(event) =>
                  onChange({ min: parseRuleNumber(event.target.value) })
                }
              />
              <RuleInput
                id={id('max')}
                label={t('builder.maxValue')}
                type="number"
                value={field.max ?? ''}
                onChange={(event) =>
                  onChange({ max: parseRuleNumber(event.target.value) })
                }
              />
              {canSetDefault && (
                <RuleInput
                  id={id('default')}
                  label={t('builder.defaultValue')}
                  type="number"
                  value={
                    typeof field.default_value === 'number'
                      ? field.default_value
                      : ''
                  }
                  onChange={(event) =>
                    onChange({
                      default_value: parseRuleNumber(event.target.value),
                    })
                  }
                />
              )}
            </div>
          )}

          {isText && canSetDefault && (
            <RuleInput
              id={id('default')}
              label={t('builder.defaultValue')}
              value={
                typeof field.default_value === 'string'
                  ? field.default_value
                  : ''
              }
              onChange={(event) =>
                onChange({ default_value: event.target.value || undefined })
              }
            />
          )}

          {field.type === 'boolean' && canSetDefault && (
            <SwitchOption
              id={id('default')}
              label={t('builder.onByDefault')}
              description={t('builder.onByDefaultHint')}
              checked={field.default_value === true}
              onCheckedChange={(checked) =>
                onChange({ default_value: checked ? true : undefined })
              }
            />
          )}

          {field.type === 'select' && canSetDefault && (
            <Field
              id={id('default')}
              label={t('builder.defaultValue')}
              className="sm:max-w-xs"
            >
              <Select
                value={
                  typeof field.default_value === 'string'
                    ? field.default_value
                    : NO_DEFAULT
                }
                disabled={builder.readOnly}
                onValueChange={(value) =>
                  onChange({
                    default_value: value === NO_DEFAULT ? undefined : value,
                  })
                }
              >
                <SelectTrigger id={id('default')} className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={NO_DEFAULT}>
                    {t('builder.noDefault')}
                  </SelectItem>
                  {(field.options || [])
                    .filter((option) => option.value)
                    .map((option) => (
                      <SelectItem
                        key={getDraftKey(option)}
                        value={option.value}
                      >
                        {option.label || option.value}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
            </Field>
          )}

          {error && <p className="text-xs text-destructive">{error}</p>}
        </div>
      )}
    </div>
  );
}
