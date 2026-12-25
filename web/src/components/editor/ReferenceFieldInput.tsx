import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import type { ContentField } from '@/lib/api';

interface ReferenceFieldInputProps {
  field: ContentField;
  value: unknown;
  onChange: (value: unknown) => void;
}

export function ReferenceFieldInput({
  field,
  value,
  onChange,
}: ReferenceFieldInputProps) {
  const { t } = useTranslation('content');
  if (field.multiple) {
    return (
      <Input
        aria-label={field.label}
        value={Array.isArray(value) ? value.join(', ') : ''}
        onChange={(event) =>
          onChange(
            event.target.value
              .split(',')
              .map((item) => item.trim())
              .filter(Boolean),
          )
        }
        placeholder={t('fields.referenceListPlaceholder')}
      />
    );
  }

  return (
    <Input
      aria-label={field.label}
      value={typeof value === 'string' ? value : ''}
      onChange={(event) => onChange(event.target.value)}
      placeholder={
        field.allowed_types?.length
          ? t('fields.referenceTypes', {
              types: field.allowed_types.join(', '),
            })
          : t('fields.referenceId')
      }
    />
  );
}
