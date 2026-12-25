import {
  ArrowDown,
  ArrowUp,
  PencilSimple,
  Plus,
  Star,
  Trash,
} from '@phosphor-icons/react';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { RowActions, RowMenuButton } from '@/components/ui/row-action';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import {
  fetchLocaleUsage,
  useManagedSiteLocales,
  useSiteLocaleMutations,
} from '@/hooks/useLocalization';
import type { ApiError, LocaleUsage, Site, SiteLocale } from '@/lib/api';
import {
  COMMON_LOCALE_CODES,
  LOCALE_CODE_PATTERN,
  languageDisplayName,
} from '@/lib/languages';
import { errorMessage } from '@/lib/utils';

const NO_FALLBACK = '__default__';

/** A fallback select: another language, or straight to the default. */
function FallbackSelect({
  id,
  code,
  value,
  locales,
  onChange,
}: {
  id: string;
  code: string;
  value: string | null;
  locales: SiteLocale[];
  onChange: (value: string | null) => void;
}) {
  const { t } = useTranslation(['sites', 'common']);
  return (
    <Select
      value={value ?? NO_FALLBACK}
      onValueChange={(next) => onChange(next === NO_FALLBACK ? null : next)}
    >
      <SelectTrigger id={id} className="w-full">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={NO_FALLBACK}>
          {t('languages.fallbackDefault')}
        </SelectItem>
        {locales
          .filter((locale) => locale.code !== code)
          .map((locale) => (
            <SelectItem key={locale.code} value={locale.code}>
              {locale.name} ({locale.code})
            </SelectItem>
          ))}
      </SelectContent>
    </Select>
  );
}

function AddLanguageDialog({
  site,
  locales,
  open,
  onOpenChange,
}: {
  site: Site;
  locales: SiteLocale[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation(['sites', 'common']);
  const { create } = useSiteLocaleMutations(site.id);
  const [code, setCode] = useState('');
  const [name, setName] = useState('');
  // The name follows the code until it is typed in.
  const [nameEdited, setNameEdited] = useState(false);
  const [fallback, setFallback] = useState<string | null>(null);

  const trimmed = code.trim();
  const taken = locales.some((locale) => locale.code === trimmed);
  const codeError =
    trimmed === ''
      ? undefined
      : !LOCALE_CODE_PATTERN.test(trimmed)
        ? t('languages.codeInvalid')
        : taken
          ? t('languages.codeTaken')
          : undefined;

  const reset = () => {
    setCode('');
    setName('');
    setNameEdited(false);
    setFallback(null);
  };

  const changeCode = (next: string) => {
    setCode(next);
    if (!nameEdited) setName(languageDisplayName(next) ?? '');
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!trimmed || codeError) return;
    create.mutate(
      {
        code: trimmed,
        name: name.trim() || trimmed,
        fallback_code: fallback,
      },
      {
        onSuccess: () => {
          toast.success(t('languages.added'));
          reset();
          onOpenChange(false);
        },
        onError: (error) =>
          toast.error(errorMessage(error, t('languages.addFailed'))),
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent>
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{t('languages.addTitle')}</DialogTitle>
            <DialogDescription>
              {t('languages.addDescription')}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              id="locale-code"
              label={t('languages.code')}
              hint={t('languages.codeHint')}
              error={codeError}
            >
              <Input
                id="locale-code"
                value={code}
                list="locale-code-suggestions"
                className="font-mono"
                placeholder="fr"
                autoComplete="off"
                spellCheck={false}
                autoFocus
                onChange={(event) => changeCode(event.target.value)}
                aria-invalid={codeError ? true : undefined}
              />
              <datalist id="locale-code-suggestions">
                {COMMON_LOCALE_CODES.filter(
                  (candidate) =>
                    !locales.some((locale) => locale.code === candidate),
                ).map((candidate) => (
                  <option key={candidate} value={candidate}>
                    {languageDisplayName(candidate)}
                  </option>
                ))}
              </datalist>
            </Field>
            <Field id="locale-name" label={t('languages.name')}>
              <Input
                id="locale-name"
                value={name}
                placeholder={t('languages.namePlaceholder')}
                onChange={(event) => {
                  setNameEdited(true);
                  setName(event.target.value);
                }}
              />
            </Field>
          </div>
          <Field
            id="locale-fallback"
            label={t('languages.fallback')}
            hint={t('languages.fallbackHint')}
          >
            <FallbackSelect
              id="locale-fallback"
              code={trimmed}
              value={fallback}
              locales={locales}
              onChange={setFallback}
            />
          </Field>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button
              type="submit"
              disabled={!trimmed || Boolean(codeError) || create.isPending}
            >
              {create.isPending
                ? t('languages.adding')
                : t('languages.addAction')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function EditLanguageDialog({
  site,
  locale,
  locales,
  onClose,
}: {
  site: Site;
  locale: SiteLocale;
  locales: SiteLocale[];
  onClose: () => void;
}) {
  const { t } = useTranslation(['sites', 'common']);
  const { update } = useSiteLocaleMutations(site.id);
  const [name, setName] = useState(locale.name);
  const [fallback, setFallback] = useState<string | null>(
    locale.fallback_code ?? null,
  );
  const nameError = name.trim() ? undefined : t('languages.nameRequired');

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (nameError) return;
    update.mutate(
      {
        code: locale.code,
        input: {
          name: name.trim(),
          // The default language is what the others fall back to.
          ...(!locale.is_default && { fallback_code: fallback }),
        },
      },
      {
        onSuccess: () => {
          toast.success(t('languages.saved'));
          onClose();
        },
        onError: (error) =>
          toast.error(errorMessage(error, t('languages.saveFailed'))),
      },
    );
  };

  return (
    <Dialog open onOpenChange={(next) => !next && onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>
              {t('languages.editTitle', { name: locale.name })}
            </DialogTitle>
            <DialogDescription>
              {t('languages.editDescription', { code: locale.code })}
            </DialogDescription>
          </DialogHeader>
          <Field
            id="locale-edit-name"
            label={t('languages.name')}
            error={nameError}
          >
            <Input
              id="locale-edit-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              aria-invalid={nameError ? true : undefined}
            />
          </Field>
          {!locale.is_default && (
            <Field
              id="locale-edit-fallback"
              label={t('languages.fallback')}
              hint={t('languages.fallbackHint')}
            >
              <FallbackSelect
                id="locale-edit-fallback"
                code={locale.code}
                value={fallback}
                locales={locales}
                onChange={setFallback}
              />
            </Field>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              {t('common:actions.cancel')}
            </Button>
            <Button
              type="submit"
              disabled={Boolean(nameError) || update.isPending}
            >
              {update.isPending
                ? t('common:actions.saving')
                : t('common:actions.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** The counts that keep a language from being deleted, as one sentence. */
function usageSummary(
  t: ReturnType<typeof useTranslation<['sites', 'common']>>['t'],
  usage: LocaleUsage,
) {
  const parts: string[] = [];
  if (usage.content_entries > 0) {
    parts.push(t('languages.usage.entries', { count: usage.content_entries }));
  }
  if (usage.fallback_for > 0) {
    parts.push(t('languages.usage.fallbacks', { count: usage.fallback_for }));
  }
  return parts.join(' ');
}

/** The translations deleting a language removes along with it. */
function removedSummary(
  t: ReturnType<typeof useTranslation<['sites', 'common']>>['t'],
  usage: LocaleUsage,
) {
  const terms = usage.term_translations ?? 0;
  const assets = usage.asset_translations ?? 0;
  const forms = usage.form_translations ?? 0;
  if (terms + assets + forms === 0) return t('languages.deleteNothing');
  return t('languages.deleteRemoves', {
    terms: t('languages.usage.terms', { count: terms }),
    assets: t('languages.usage.assets', { count: assets }),
    forms: t('languages.usage.forms', { count: forms }),
  });
}

export function SiteLanguagesSection({ site }: { site: Site }) {
  const { t } = useTranslation(['sites', 'common']);
  const { data: locales = [], isLoading } = useManagedSiteLocales(site.id);
  const { update, makeDefault, remove } = useSiteLocaleMutations(site.id);
  const { confirmDelete, dialog: confirmDialog } = useConfirmDelete();
  const [addOpen, setAddOpen] = useState(false);
  const [editing, setEditing] = useState<SiteLocale | null>(null);
  const [moving, setMoving] = useState(false);
  const byCode = new Map(locales.map((locale) => [locale.code, locale]));

  // Positions are rewritten to the new order, so gaps left by deleted
  // languages close up as a side effect.
  const move = async (index: number, offset: -1 | 1) => {
    const order = [...locales];
    const [moved] = order.splice(index, 1);
    order.splice(index + offset, 0, moved);
    setMoving(true);
    try {
      for (const [position, locale] of order.entries()) {
        if (locale.position === position) continue;
        await update.mutateAsync({ code: locale.code, input: { position } });
      }
    } catch (error) {
      toast.error(errorMessage(error, t('languages.reorderFailed')));
    } finally {
      setMoving(false);
    }
  };

  const setDefault = (locale: SiteLocale) =>
    makeDefault.mutate(locale.code, {
      onSuccess: () =>
        toast.success(t('languages.defaultChanged', { name: locale.name })),
      onError: (error) =>
        toast.error(errorMessage(error, t('languages.defaultFailed'))),
    });

  const handleDelete = async (locale: SiteLocale) => {
    let usage: LocaleUsage;
    try {
      usage = await fetchLocaleUsage(site.id, locale.code);
    } catch (error) {
      toast.error(errorMessage(error, t('languages.deleteFailed')));
      return;
    }
    if (usage.content_entries > 0 || usage.fallback_for > 0) {
      toast.error(t('languages.inUse', { name: locale.name }), {
        description: usageSummary(t, usage),
      });
      return;
    }
    const confirmed = await confirmDelete({
      title: t('languages.deleteTitle', { name: locale.name }),
      description: removedSummary(t, usage),
    });
    if (!confirmed) return;
    remove.mutate(locale.code, {
      onSuccess: () => toast.success(t('languages.deleted')),
      onError: (error) => {
        const usageDetails = (error as Partial<ApiError>).details?.usage as
          | LocaleUsage
          | undefined;
        toast.error(
          usageDetails
            ? t('languages.inUse', { name: locale.name })
            : errorMessage(error, t('languages.deleteFailed')),
          usageDetails
            ? { description: usageSummary(t, usageDetails) }
            : undefined,
        );
      },
    });
  };

  return (
    <>
      <SettingsCard
        title={t('languages.title')}
        description={t('languages.description')}
        action={
          <Button size="sm" onClick={() => setAddOpen(true)}>
            <Plus />
            {t('languages.add')}
          </Button>
        }
        contentClassName="divide-y-0"
      >
        {isLoading ? (
          <p className="px-5 py-8 text-center text-sm text-muted-foreground sm:px-6">
            {t('languages.loading')}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('languages.columns.language')}</TableHead>
                <TableHead>{t('languages.columns.fallback')}</TableHead>
                <TableHead className="w-20">
                  <span className="sr-only">{t('common:table.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {locales.map((locale, index) => {
                const fallback = locale.fallback_code
                  ? byCode.get(locale.fallback_code)
                  : undefined;
                return (
                  <TableRow key={locale.code}>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium">{locale.name}</span>
                        <code className="font-mono text-xs text-muted-foreground">
                          {locale.code}
                        </code>
                        {locale.is_default && (
                          <Badge variant="outline">
                            {t('languages.defaultBadge')}
                          </Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {locale.is_default
                        ? '—'
                        : (fallback?.name ?? t('languages.fallsBackToDefault'))}
                    </TableCell>
                    <TableCell>
                      <RowActions>
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <RowMenuButton
                              label={t('languages.actionsFor', {
                                name: locale.name,
                              })}
                            />
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            <DropdownMenuItem
                              onSelect={() => setEditing(locale)}
                            >
                              <PencilSimple />
                              {t('languages.edit')}
                            </DropdownMenuItem>
                            {!locale.is_default && (
                              <DropdownMenuItem
                                onSelect={() => setDefault(locale)}
                                disabled={makeDefault.isPending}
                              >
                                <Star />
                                {t('languages.makeDefault')}
                              </DropdownMenuItem>
                            )}
                            <DropdownMenuItem
                              onSelect={() => void move(index, -1)}
                              disabled={index === 0 || moving}
                            >
                              <ArrowUp />
                              {t('languages.moveUp')}
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              onSelect={() => void move(index, 1)}
                              disabled={index === locales.length - 1 || moving}
                            >
                              <ArrowDown />
                              {t('languages.moveDown')}
                            </DropdownMenuItem>
                            {!locale.is_default && (
                              <>
                                <DropdownMenuSeparator />
                                <DropdownMenuItem
                                  variant="destructive"
                                  onSelect={() => void handleDelete(locale)}
                                >
                                  <Trash />
                                  {t('common:actions.delete')}
                                </DropdownMenuItem>
                              </>
                            )}
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </RowActions>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </SettingsCard>

      <AddLanguageDialog
        site={site}
        locales={locales}
        open={addOpen}
        onOpenChange={setAddOpen}
      />
      {editing && (
        <EditLanguageDialog
          site={site}
          locale={editing}
          locales={locales}
          onClose={() => setEditing(null)}
        />
      )}
      {confirmDialog}
    </>
  );
}
