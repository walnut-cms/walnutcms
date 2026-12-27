import {
  EnvelopeSimple,
  Plus,
  User,
  UsersThree,
  WarningCircle,
  X,
} from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import type {
  FormEmailNotify,
  FormEmailOptions,
  FormEmailTarget,
} from '@/lib/api';
import { cn } from '@/lib/utils';
import { countRecipients, isEmailAddress } from './formEmail';

const RECIPIENT_FIELDS = ['to', 'cc', 'bcc'] as const;
type RecipientField = (typeof RECIPIENT_FIELDS)[number];
type Recipients = Pick<FormEmailNotify, RecipientField>;

/** People listed at once; a longer list is narrowed by searching. */
const PEOPLE_LIMIT = 50;

const targetKey = ({ type, value }: FormEmailTarget) => `${type}:${value}`;

/** To, CC and BCC, each holding roles, people and plain addresses. */
export function RecipientsField({
  id,
  notify,
  options,
  error,
  onChange,
}: {
  id: string;
  notify: FormEmailNotify;
  /** Undefined while loading. */
  options: FormEmailOptions | undefined;
  error?: string;
  onChange: (recipients: Partial<Recipients>) => void;
}) {
  const { t } = useTranslation('forms');
  const picked = new Set(
    RECIPIENT_FIELDS.flatMap((field) => notify[field].map(targetKey)),
  );
  const count = options ? countRecipients(notify, options) : 0;
  return (
    <fieldset className="grid min-w-0 gap-2">
      <legend className="mb-2 text-sm leading-5 font-medium">
        {t('emails.recipients')}
      </legend>
      <div
        className={cn(
          'divide-y divide-border rounded-lg border border-border-strong bg-card shadow-xs dark:bg-surface-raised',
          error && 'border-destructive',
        )}
      >
        {RECIPIENT_FIELDS.map((field) => (
          <div key={field} className="flex items-start gap-2 py-1.5 pr-2 pl-3">
            <span className="w-8 shrink-0 pt-1 text-[13px] text-muted-foreground">
              {t(`emails.fields.${field}`)}
            </span>
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
              {notify[field].map((target) => (
                <RecipientChip
                  key={targetKey(target)}
                  target={target}
                  options={options}
                  onRemove={() =>
                    onChange({
                      [field]: notify[field].filter((item) => item !== target),
                    })
                  }
                />
              ))}
              <AddRecipient
                field={field}
                options={options}
                picked={picked}
                invalid={field === 'to' && Boolean(error)}
                describedBy={`${id}-hint`}
                onAdd={(target) =>
                  onChange({ [field]: [...notify[field], target] })
                }
              />
            </div>
          </div>
        ))}
      </div>
      <p
        id={`${id}-hint`}
        className={cn(
          'text-xs',
          error ? 'text-destructive' : 'text-muted-foreground',
        )}
      >
        {error ??
          (options && picked.size > 0
            ? t('emails.reach', { count })
            : t('emails.reachNone'))}
      </p>
    </fieldset>
  );
}

const TARGET_ICONS = {
  role: UsersThree,
  user: User,
  address: EnvelopeSimple,
} as const;

function RecipientChip({
  target,
  options,
  onRemove,
}: {
  target: FormEmailTarget;
  options: FormEmailOptions | undefined;
  onRemove: () => void;
}) {
  const { t } = useTranslation('forms');
  let name = target.value;
  let missing = false;
  if (target.type === 'role') {
    const role = options?.roles.find(({ key }) => key === target.value);
    name = t('emails.role', { name: role?.name ?? target.value });
    missing = Boolean(options) && !role;
  } else if (target.type === 'user') {
    const person = options?.people.find(({ id }) => id === target.value);
    // An ID means nothing to the reader, so it is never shown.
    name =
      person?.name || person?.email || (options ? t('emails.noAccess') : '…');
    missing = Boolean(options) && !person;
  }
  const Icon = missing ? WarningCircle : TARGET_ICONS[target.type];
  return (
    <span
      title={missing ? t('emails.noAccessHint') : undefined}
      className={cn(
        'inline-flex h-7 max-w-full items-center gap-1.5 rounded-md bg-foreground/5 pr-0.5 pl-2 text-[13px]',
        missing && 'bg-warning-solid/10 text-warning',
      )}
    >
      <Icon
        aria-hidden="true"
        className={cn('size-3.5 shrink-0', !missing && 'text-muted-foreground')}
      />
      <span className="min-w-0 truncate">{name}</span>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        className="size-6 text-muted-foreground hover:text-foreground max-sm:size-6"
        aria-label={t('emails.remove', { name })}
        onClick={onRemove}
      >
        <X className="size-3" />
      </Button>
    </span>
  );
}

function AddRecipient({
  field,
  options,
  picked,
  invalid,
  describedBy,
  onAdd,
}: {
  field: RecipientField;
  options: FormEmailOptions | undefined;
  picked: Set<string>;
  invalid: boolean;
  describedBy: string;
  onAdd: (target: FormEmailTarget) => void;
}) {
  const { t } = useTranslation(['forms', 'common']);
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const query = search.trim().toLowerCase();

  const available = (target: FormEmailTarget, ...texts: string[]) =>
    !picked.has(targetKey(target)) &&
    texts.some((text) => text.toLowerCase().includes(query));
  const roles = (options?.roles ?? []).filter(({ key, name }) =>
    available({ type: 'role', value: key }, name),
  );
  const people = (options?.people ?? []).filter(({ id, name, email }) =>
    available({ type: 'user', value: id }, name, email),
  );
  const address: FormEmailTarget = { type: 'address', value: query };
  const canAddAddress =
    isEmailAddress(query) &&
    !picked.has(targetKey(address)) &&
    !people.some((person) => person.email.toLowerCase() === query);

  const add = (target: FormEmailTarget) => {
    onAdd(target);
    setSearch('');
  };

  return (
    <Popover
      modal
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        setSearch('');
      }}
    >
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="text-muted-foreground hover:text-foreground"
          aria-label={t('emails.addTo', { field: t(`emails.fields.${field}`) })}
          aria-invalid={invalid ? true : undefined}
          aria-describedby={describedBy}
        >
          <Plus />
          {t('emails.add')}
        </Button>
      </PopoverTrigger>
      <PopoverContent className="w-80 overflow-hidden p-0" align="start">
        <Command shouldFilter={false} label={t('emails.search')}>
          <CommandInput
            placeholder={t('emails.search')}
            value={search}
            onValueChange={setSearch}
          />
          <CommandList>
            <CommandEmpty className="px-3 py-4 text-sm text-muted-foreground">
              {query ? t('emails.noMatch') : t('emails.typeAddress')}
            </CommandEmpty>
            {canAddAddress && (
              <CommandGroup>
                <CommandItem
                  value={targetKey(address)}
                  onSelect={() => add(address)}
                >
                  <EnvelopeSimple />
                  <span className="min-w-0 truncate">
                    {t('emails.addAddress', { address: query })}
                  </span>
                </CommandItem>
              </CommandGroup>
            )}
            {roles.length > 0 && (
              <CommandGroup heading={t('emails.roles')}>
                {roles.map(({ key, name }) => (
                  <CommandItem
                    key={key}
                    value={`role:${key}`}
                    onSelect={() => add({ type: 'role', value: key })}
                  >
                    <UsersThree />
                    <span className="min-w-0 truncate">{name}</span>
                  </CommandItem>
                ))}
              </CommandGroup>
            )}
            {people.length > 0 && (
              <CommandGroup heading={t('emails.people')}>
                {people.slice(0, PEOPLE_LIMIT).map(({ id, name, email }) => (
                  <CommandItem
                    key={id}
                    value={`user:${id}`}
                    onSelect={() => add({ type: 'user', value: id })}
                  >
                    <User />
                    <span className="min-w-0 flex-1 truncate">
                      {name || email}
                    </span>
                    {name && (
                      <span className="min-w-0 truncate text-xs text-muted-foreground">
                        {email}
                      </span>
                    )}
                  </CommandItem>
                ))}
              </CommandGroup>
            )}
            {people.length > PEOPLE_LIMIT && (
              <p className="px-3 pt-1 pb-3 text-xs text-muted-foreground">
                {t('common:picker.more', { count: PEOPLE_LIMIT })}
              </p>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
