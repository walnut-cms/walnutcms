import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from 'react';
import { toast } from 'sonner';
import { i18n } from '@/i18n';
import { api, type Settings } from '@/lib/api';
import { formatCount } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

export const settingsQueryKey = ['settings'] as const;

export function useSettingsQuery() {
  return useQuery({
    queryKey: settingsQueryKey,
    queryFn: () => api.get<Settings>('/admin/settings'),
  });
}

type Drafts = Record<string, unknown>;

interface SettingsDraftContextValue {
  drafts: Drafts;
  /** Stores an edit, or drops it when it matches the saved value again. */
  setDraft: (key: string, value: unknown, saved: unknown) => void;
  clearDrafts: (keys: readonly string[]) => void;
}

const SettingsDraftContext = createContext<SettingsDraftContextValue | null>(
  null,
);

function sameValue(a: unknown, b: unknown) {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * Holds unsaved edits for the whole settings page, keyed by setting, so an
 * edit survives switching sections and the nav can show where edits are.
 */
export function SettingsDraftProvider({ children }: { children: ReactNode }) {
  const [drafts, setDrafts] = useState<Drafts>({});
  const hasDrafts = Object.keys(drafts).length > 0;

  const setDraft = useCallback(
    (key: string, value: unknown, saved: unknown) => {
      setDrafts((current) => {
        const next = { ...current };
        if (sameValue(value, saved)) {
          delete next[key];
        } else {
          next[key] = value;
        }
        return next;
      });
    },
    [],
  );

  const clearDrafts = useCallback((keys: readonly string[]) => {
    setDrafts((current) => {
      const next = { ...current };
      for (const key of keys) delete next[key];
      return next;
    });
  }, []);

  useEffect(() => {
    if (!hasDrafts) return;
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [hasDrafts]);

  const value = useMemo(
    () => ({ drafts, setDraft, clearDrafts }),
    [drafts, setDraft, clearDrafts],
  );

  return (
    <SettingsDraftContext.Provider value={value}>
      {children}
    </SettingsDraftContext.Provider>
  );
}

export function useSettingsDrafts() {
  const context = useContext(SettingsDraftContext);
  if (!context) {
    throw new Error('useSettingsDrafts must be used in SettingsDraftProvider');
  }
  return context;
}

/** Whether any of these draft keys holds an unsaved edit. */
export function useHasDrafts(keys: readonly string[]) {
  const { drafts } = useSettingsDrafts();
  return keys.some((key) => key in drafts);
}

/**
 * Edits one group of instance settings that a card saves together. Only the
 * keys that changed are sent, and other cards' edits stay untouched.
 */
export function useSettingsForm<K extends keyof Settings>(
  keys: readonly K[],
  defaults: Pick<Required<Settings>, K>,
) {
  const queryClient = useQueryClient();
  const { data: saved, isLoading } = useSettingsQuery();
  const { drafts, setDraft, clearDrafts } = useSettingsDrafts();

  const savedValue = <Key extends K>(key: Key): Required<Settings>[Key] =>
    (saved?.[key] ?? defaults[key]) as Required<Settings>[Key];

  const values = {} as Pick<Required<Settings>, K>;
  for (const key of keys) {
    values[key] = (
      key in drafts ? drafts[key] : savedValue(key)
    ) as Required<Settings>[K];
  }
  const dirtyKeys = keys.filter((key) => key in drafts);

  const set = <Key extends K>(key: Key, value: Required<Settings>[Key]) => {
    setDraft(key, value, savedValue(key));
  };

  const mutation = useMutation({
    mutationFn: (payload: Partial<Settings>) =>
      api.put('/admin/settings', payload),
    onSuccess: async (_data, payload) => {
      queryClient.setQueryData<Settings>(settingsQueryKey, (current) => ({
        ...(current ?? {}),
        ...payload,
      }));
      clearDrafts(Object.keys(payload));
      toast.success(i18n.t('settings:saved'));
      // The server normalizes some values, such as origins.
      await queryClient.invalidateQueries({ queryKey: settingsQueryKey });
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const save = () => {
    if (dirtyKeys.length === 0) return;
    const payload: Partial<Settings> = {};
    for (const key of dirtyKeys) {
      payload[key] = drafts[key] as Settings[K];
    }
    mutation.mutate(payload);
  };

  return {
    values,
    set,
    isLoading,
    dirty: dirtyKeys.length > 0,
    reset: () => clearDrafts(keys),
    save,
    isSaving: mutation.isPending,
  };
}

/** A message when a whole number falls outside its allowed range. */
export function rangeError(
  value: number,
  min: number,
  max: number,
): string | undefined {
  if (!Number.isInteger(value)) {
    return i18n.t('settings:validation.wholeNumber');
  }
  if (value < min || value > max) {
    return i18n.t('settings:validation.range', {
      min: formatCount(min),
      max: formatCount(max),
    });
  }
  return undefined;
}
