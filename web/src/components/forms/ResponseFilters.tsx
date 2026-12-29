import { FunnelSimple } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuPortal,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { RemovableChip } from '@/components/ui/removable-chip';
import type { FormAnswerFilters, FormField } from '@/lib/api';
import { canFilterByAnswer } from '@/lib/formAnswerFilters';
import { cn } from '@/lib/utils';

const ANY = '';

interface ResponseFiltersProps {
  fields: FormField[];
  answers: FormAnswerFilters;
  /** Replaces one field's filter; no values removes it. */
  onChange: (key: string, values: string[]) => void;
}

/** Filters responses by dropdown and checkbox answers. */
export function ResponseFilterMenu({
  fields,
  answers,
  onChange,
}: ResponseFiltersProps) {
  const { t } = useTranslation('forms');
  const filterable = fields.filter(canFilterByAnswer);
  if (filterable.length === 0) return null;
  const active = Object.keys(answers).length > 0;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          className={cn(active && 'border-brand/40 bg-brand-soft text-violet')}
        >
          <FunnelSimple />
          {t('responses.filter.button')}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-56">
        {filterable.map((field) => (
          <DropdownMenuSub key={field.key}>
            <DropdownMenuSubTrigger>
              <span className="min-w-0 truncate">{field.label}</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuPortal>
              <DropdownMenuSubContent
                collisionPadding={8}
                className="max-h-(--radix-dropdown-menu-content-available-height) max-w-64 overflow-y-auto"
              >
                {field.type === 'checkbox' ? (
                  <DropdownMenuRadioGroup
                    value={answers[field.key]?.[0] ?? ANY}
                    onValueChange={(value) =>
                      onChange(field.key, value === ANY ? [] : [value])
                    }
                  >
                    <DropdownMenuRadioItem value={ANY}>
                      {t('responses.filter.any')}
                    </DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="true">
                      {t('responses.checked')}
                    </DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="false">
                      {t('responses.notChecked')}
                    </DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                ) : (
                  <OptionItems
                    field={field}
                    picked={answers[field.key] ?? []}
                    onChange={(values) => onChange(field.key, values)}
                  />
                )}
              </DropdownMenuSubContent>
            </DropdownMenuPortal>
          </DropdownMenuSub>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function OptionItems({
  field,
  picked,
  onChange,
}: {
  field: FormField;
  picked: string[];
  onChange: (values: string[]) => void;
}) {
  return field.options?.map((option) => (
    <DropdownMenuCheckboxItem
      key={option.value}
      checked={picked.includes(option.value)}
      // Stay open, so several options can be picked in one go.
      onSelect={(event) => event.preventDefault()}
      onCheckedChange={(checked) =>
        onChange(
          checked
            ? [...picked, option.value]
            : picked.filter((value) => value !== option.value),
        )
      }
    >
      <span className="min-w-0 truncate">{option.label}</span>
    </DropdownMenuCheckboxItem>
  ));
}

/** The filters in use, each with a button to remove it. */
export function ResponseFilterChips({
  fields,
  answers,
  onChange,
}: ResponseFiltersProps) {
  const { t } = useTranslation('forms');
  const active = fields.filter((field) => answers[field.key]);
  if (active.length === 0) return null;
  const answerLabel = (field: FormField, value: string) => {
    if (field.type === 'checkbox')
      return value === 'true'
        ? t('responses.checked')
        : t('responses.notChecked');
    return (
      field.options?.find((option) => option.value === value)?.label ?? value
    );
  };
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {active.map((field) => (
        <RemovableChip
          key={field.key}
          removeLabel={t('responses.filter.remove', { name: field.label })}
          onRemove={() => onChange(field.key, [])}
        >
          <span className="text-muted-foreground">{field.label}:</span>{' '}
          {answers[field.key]
            .map((value) => answerLabel(field, value))
            .join(', ')}
        </RemovableChip>
      ))}
    </div>
  );
}
