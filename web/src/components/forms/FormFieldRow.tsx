import {
  ArrowDown,
  ArrowUp,
  CaretDown,
  Plus,
  Trash,
} from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { RowAction, RowMenuButton } from '@/components/ui/row-action';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import type { FormFieldType } from '@/lib/api';
import { cn } from '@/lib/utils';
import {
  FIELD_TYPES,
  type FieldDraft,
  type FieldErrors,
  type OptionDraft,
  PLACEHOLDER_TYPES,
} from './formDrafts';

/**
 * One question in the form editor. Its header line (number, question, type)
 * always shows and opens or closes the row. Open, the row shows what it asks
 * and its type, its key and placeholder, and its options when it is a
 * dropdown. Moving and removing live in the row's `…` menu.
 */
export function FormFieldRow({
  field,
  index,
  count,
  errors,
  onLabelChange,
  onTypeChange,
  onChange,
  onOptionLabelChange,
  onOptionChange,
  onAddOption,
  onRemoveOption,
  onMove,
  onToggle,
  onRemove,
}: {
  field: FieldDraft;
  index: number;
  count: number;
  errors?: FieldErrors;
  onLabelChange: (label: string) => void;
  onTypeChange: (type: FormFieldType) => void;
  onChange: (patch: Partial<FieldDraft>) => void;
  onOptionLabelChange: (optionId: string, label: string) => void;
  onOptionChange: (optionId: string, patch: Partial<OptionDraft>) => void;
  onAddOption: () => void;
  onRemoveOption: (option: OptionDraft) => void;
  onMove: (direction: -1 | 1) => void;
  onToggle: () => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation(['forms', 'common']);
  const ids = {
    label: `field-label-${field._id}`,
    type: `field-type-${field._id}`,
    required: `field-required-${field._id}`,
    key: `field-key-${field._id}`,
    placeholder: `field-placeholder-${field._id}`,
    options: `field-options-${field._id}`,
    body: `field-body-${field._id}`,
  };
  const name =
    field.label.trim() || t('field.fallbackName', { number: index + 1 });
  const typeLabel =
    FIELD_TYPES.find((type) => type.value === field.type)?.label ?? field.type;
  const hasErrors = Boolean(errors?.label || errors?.key || errors?.options);

  return (
    <li data-testid="form-field-row" className="px-5 py-3 sm:px-6">
      <div className="flex items-center gap-2">
        <button
          type="button"
          aria-expanded={field._expanded}
          aria-controls={ids.body}
          onClick={onToggle}
          className="flex min-w-0 flex-1 items-center gap-3 rounded-md py-1.5 text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35"
        >
          <span
            aria-hidden="true"
            className="flex size-5 shrink-0 items-center justify-center rounded-md bg-muted text-[11px] font-medium tabular-nums text-muted-foreground"
          >
            {index + 1}
          </span>
          <span
            className={cn(
              'min-w-0 truncate text-sm font-medium',
              !field.label.trim() && 'text-muted-foreground',
            )}
          >
            {field.label.trim() || t('field.untitled')}
          </span>
          <span className="shrink-0 text-xs text-muted-foreground">
            {typeLabel}
            {field.required && ` · ${t('field.required')}`}
          </span>
          {hasErrors && !field._expanded && (
            <span className="shrink-0 text-xs text-destructive">
              {t('field.needsFixing')}
            </span>
          )}
          <CaretDown
            aria-hidden="true"
            className={cn(
              'ml-auto size-4 shrink-0 text-muted-foreground transition-transform duration-150 ease-out motion-reduce:transition-none',
              field._expanded && 'rotate-180',
            )}
          />
        </button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <RowMenuButton label={t('field.actionsFor', { name })} />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem disabled={index === 0} onClick={() => onMove(-1)}>
              <ArrowUp className="h-4 w-4" />
              {t('field.moveUp')}
            </DropdownMenuItem>
            <DropdownMenuItem
              disabled={index === count - 1}
              onClick={() => onMove(1)}
            >
              <ArrowDown className="h-4 w-4" />
              {t('field.moveDown')}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem className="text-destructive" onClick={onRemove}>
              <Trash className="h-4 w-4" />
              {t('field.remove')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {field._expanded && (
        <div id={ids.body} className="space-y-4 pt-3 pb-2 sm:pl-8">
          <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_10rem_auto]">
            <Field
              id={ids.label}
              label={t('field.question')}
              error={errors?.label}
            >
              <Input
                id={ids.label}
                value={field.label}
                onChange={(event) => onLabelChange(event.target.value)}
                placeholder={t('field.questionPlaceholder')}
                aria-invalid={errors?.label ? true : undefined}
                aria-describedby={fieldDescribedBy(
                  ids.label,
                  false,
                  errors?.label,
                )}
              />
            </Field>
            <Field id={ids.type} label={t('field.type')}>
              <Select
                value={field.type}
                onValueChange={(value) => onTypeChange(value as FormFieldType)}
              >
                <SelectTrigger id={ids.type} className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FIELD_TYPES.map((type) => (
                    <SelectItem key={type.value} value={type.value}>
                      {type.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field id={ids.required} label={t('field.required')}>
              <div className="flex h-9 items-center">
                <Switch
                  id={ids.required}
                  checked={field.required ?? false}
                  onCheckedChange={(checked) => onChange({ required: checked })}
                />
              </div>
            </Field>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              id={ids.key}
              label={t('field.key')}
              hint={t('field.keyHint')}
              error={errors?.key}
            >
              <Input
                id={ids.key}
                className="font-mono text-sm"
                value={field.key}
                onChange={(event) =>
                  onChange({ key: event.target.value, _keyEdited: true })
                }
                placeholder={t('field.keyPlaceholder')}
                aria-invalid={errors?.key ? true : undefined}
                aria-describedby={fieldDescribedBy(ids.key, true, errors?.key)}
              />
            </Field>
            {PLACEHOLDER_TYPES.includes(field.type) && (
              <Field id={ids.placeholder} label={t('field.placeholder')}>
                <Input
                  id={ids.placeholder}
                  value={field.placeholder ?? ''}
                  onChange={(event) =>
                    onChange({ placeholder: event.target.value })
                  }
                  placeholder={t('field.placeholderHint')}
                />
              </Field>
            )}
          </div>

          {field.type === 'select' && (
            <fieldset
              className="space-y-2"
              aria-describedby={
                errors?.options ? `${ids.options}-error` : undefined
              }
            >
              <legend className="mb-2 text-sm font-medium leading-5">
                {t('field.options')}
              </legend>
              <ul className="space-y-2">
                {field.options.map((option, optionIndex) => (
                  <li key={option._id} className="flex items-center gap-2">
                    <Input
                      aria-label={t('field.optionLabel', {
                        number: optionIndex + 1,
                      })}
                      value={option.label}
                      onChange={(event) =>
                        onOptionLabelChange(option._id, event.target.value)
                      }
                      placeholder={t('field.optionLabelPlaceholder')}
                    />
                    <Input
                      aria-label={t('field.optionValue', {
                        number: optionIndex + 1,
                      })}
                      className="font-mono text-sm sm:w-48 sm:shrink-0"
                      value={option.value}
                      onChange={(event) =>
                        onOptionChange(option._id, {
                          value: event.target.value,
                          _valueEdited: true,
                        })
                      }
                      placeholder={t('field.optionValuePlaceholder')}
                    />
                    <RowAction
                      label={t('field.removeOption')}
                      destructive
                      onClick={() => onRemoveOption(option)}
                    >
                      <Trash />
                    </RowAction>
                  </li>
                ))}
              </ul>
              {errors?.options && (
                <p
                  id={`${ids.options}-error`}
                  className="text-xs text-destructive"
                >
                  {errors.options}
                </p>
              )}
              <Button variant="ghost" size="sm" onClick={onAddOption}>
                <Plus className="h-4 w-4" />
                {t('field.addOption')}
              </Button>
            </fieldset>
          )}
        </div>
      )}
    </li>
  );
}
