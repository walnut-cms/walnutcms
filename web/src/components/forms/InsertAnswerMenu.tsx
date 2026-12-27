import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import type { FormField } from '@/lib/api';
import { insertableFields } from './formEmail';

/** Lists the form's questions; picking one inserts the visitor's answer. */
export function InsertAnswerMenu({
  fields,
  onInsert,
  onClosed,
  children,
}: {
  fields: FormField[];
  onInsert: (token: string) => void;
  /** Runs once the menu is gone, to put the cursor back in the text. */
  onClosed: () => void;
  /** The button that opens the menu. */
  children: ReactNode;
}) {
  const { t } = useTranslation('forms');
  const options = insertableFields(fields);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        className="max-w-72"
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          onClosed();
        }}
      >
        {options.length === 0 && (
          <DropdownMenuItem disabled>
            {t('emails.nothingToInsert')}
          </DropdownMenuItem>
        )}
        {options.map((field) => (
          <DropdownMenuItem
            key={field.key}
            onSelect={() => onInsert(`{${field.key}}`)}
          >
            <span className="min-w-0 truncate">{field.label || field.key}</span>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
