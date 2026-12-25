import { Plus, X } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { useAuth } from '@/contexts/AuthContext';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import { i18n } from '@/i18n';
import { type APIBehavior, type APIMode, api } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { CachePoliciesCard } from './APICachePolicies';
import {
  describedBy,
  errorId,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from './SettingsCard';
import { useSettingsDrafts, useSettingsForm } from './settingsForm';

/** Draft key for the default API mode, which has its own endpoint. */
export const API_MODE_DRAFT_KEY = 'api_behavior.default_mode';

export const apiModeOptions: { value: APIMode; label: string }[] = [
  {
    value: 'rest',
    get label() {
      return i18n.t('settings:api.modes.rest');
    },
  },
  {
    value: 'graphql',
    get label() {
      return i18n.t('settings:api.modes.graphql');
    },
  },
  {
    value: 'both',
    get label() {
      return i18n.t('settings:api.modes.both');
    },
  },
  {
    value: 'disabled',
    get label() {
      return i18n.t('settings:api.modes.disabled');
    },
  },
];

function DefaultAPIModeCard() {
  const { t } = useTranslation('settings');
  const queryClient = useQueryClient();
  const { drafts, setDraft, clearDrafts } = useSettingsDrafts();
  const { data: apiBehavior, isLoading } = useQuery({
    queryKey: ['api-behavior'],
    queryFn: () => api.get<APIBehavior>('/admin/api-behavior'),
  });
  const savedMode = apiBehavior?.default_mode ?? 'rest';
  const dirty = API_MODE_DRAFT_KEY in drafts;
  const mode = (dirty ? drafts[API_MODE_DRAFT_KEY] : savedMode) as APIMode;

  const mutation = useMutation({
    mutationFn: (defaultMode: APIMode) =>
      api.put<APIBehavior>('/admin/api-behavior', {
        default_mode: defaultMode,
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['api-behavior'] });
      clearDrafts([API_MODE_DRAFT_KEY]);
      toast.success(t('api.modeSaved'));
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  return (
    <SettingsCard
      title={t('api.title')}
      description={t('api.description')}
      footer={
        <SettingsSaveFooter
          dirty={dirty}
          saving={mutation.isPending}
          onSave={() => mutation.mutate(mode)}
          onReset={() => clearDrafts([API_MODE_DRAFT_KEY])}
          note="Each site can override this in its settings."
        />
      }
    >
      <SettingRow
        controlId="default_api_mode"
        label={t('api.defaultMode')}
        description={t('api.defaultModeHint')}
      >
        <Select
          value={mode}
          onValueChange={(value) =>
            setDraft(API_MODE_DRAFT_KEY, value, savedMode)
          }
          disabled={isLoading}
        >
          <SelectTrigger
            id="default_api_mode"
            className="w-full sm:w-48"
            aria-describedby={describedBy('default_api_mode')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {apiModeOptions.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </SettingRow>
    </SettingsCard>
  );
}

const ORIGIN_KEYS = ['allowed_origins'] as const;
const ORIGIN_DEFAULTS = { allowed_origins: [] as string[] };
const MAX_ORIGINS = 50;

/**
 * Turns typed text into the origin a browser sends, or explains why it is
 * not one. Mirrors the server's validation.
 */
export function parseOrigin(text: string): {
  origin?: string;
  error?: string;
} {
  const trimmed = text.trim();
  if (!trimmed) return { error: i18n.t('settings:origins.required') };
  if (trimmed.includes('*')) {
    return { error: i18n.t('settings:origins.noWildcards') };
  }
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return { error: i18n.t('settings:origins.invalid') };
  }
  if (
    (url.protocol !== 'https:' && url.protocol !== 'http:') ||
    url.username ||
    url.password ||
    url.pathname !== '/' ||
    url.search ||
    url.hash
  ) {
    return { error: i18n.t('settings:origins.originOnly') };
  }
  return { origin: url.origin };
}

function AllowedOriginsCard() {
  const { t } = useTranslation(['settings', 'common']);
  const form = useSettingsForm(ORIGIN_KEYS, ORIGIN_DEFAULTS);
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const origins = form.values.allowed_origins;
  const [text, setText] = useState('');
  const [error, setError] = useState<string>();

  const addOrigin = (event: FormEvent) => {
    event.preventDefault();
    const parsed = parseOrigin(text);
    if (!parsed.origin) {
      setError(parsed.error);
      return;
    }
    if (origins.includes(parsed.origin)) {
      setError(t('origins.duplicate', { origin: parsed.origin }));
      return;
    }
    if (origins.length >= MAX_ORIGINS) {
      setError(t('origins.tooMany', { count: MAX_ORIGINS }));
      return;
    }
    form.set('allowed_origins', [...origins, parsed.origin]);
    setText('');
    setError(undefined);
  };

  return (
    <SettingsCard
      title={t('origins.title')}
      description={t('origins.description')}
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          saving={form.isSaving}
          onSave={form.save}
          onReset={form.reset}
          note="Changes apply without a restart."
        />
      }
    >
      {origins.length === 0 ? (
        <SettingRow
          label={t('origins.empty')}
          description={t('origins.emptyHint')}
        />
      ) : (
        <ul aria-label={t('origins.title')} className="divide-y divide-border">
          {origins.map((origin) => (
            <li
              key={origin}
              className="flex items-center justify-between gap-3 px-5 py-2.5 sm:px-6"
            >
              <span className="min-w-0 truncate text-sm">{origin}</span>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('origins.removeNamed', { origin })}
                onClick={async () => {
                  const confirmed = await confirmDelete({
                    title: t('common:confirm.removeTitle', { subject: origin }),
                    confirmLabel: t('common:actions.remove'),
                    description: removeOnSaveNote(),
                  });
                  if (!confirmed) return;
                  form.set(
                    'allowed_origins',
                    origins.filter((item) => item !== origin),
                  );
                }}
              >
                <X />
              </Button>
            </li>
          ))}
        </ul>
      )}
      <form
        className="flex flex-col gap-2 px-5 py-4 sm:px-6"
        onSubmit={addOrigin}
      >
        <label htmlFor="new_origin" className="text-sm font-medium">
          {t('origins.addLabel')}
        </label>
        <div className="flex flex-col gap-2 sm:flex-row">
          <Input
            id="new_origin"
            className="font-mono sm:max-w-sm"
            value={text}
            onChange={(event) => {
              setText(event.target.value);
              setError(undefined);
            }}
            placeholder="https://app.example.com"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? errorId('new_origin') : undefined}
            disabled={form.isLoading}
          />
          <Button
            type="submit"
            variant="outline"
            disabled={form.isLoading || !text.trim()}
          >
            <Plus />
            {t('origins.add')}
          </Button>
        </div>
        {error && (
          <p id={errorId('new_origin')} className="text-sm text-destructive">
            {error}
          </p>
        )}
      </form>
      {confirmDeleteDialog}
    </SettingsCard>
  );
}

export function APISettingsSection() {
  const { t } = useTranslation('settings');
  const { user } = useAuth();
  const isSuperAdmin = user?.role === 'super_admin';

  return (
    <>
      {isSuperAdmin && <DefaultAPIModeCard />}
      <AllowedOriginsCard />
      {isSuperAdmin && (
        <CachePoliciesCard
          title={t('cache.title')}
          description={t('cache.description')}
        />
      )}
    </>
  );
}
