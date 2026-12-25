import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import {
  type AITranslateRequest,
  type AITranslateResponse,
  type AITranslateStringsRequest,
  type AITranslateStringsResponse,
  type AssetTranslation,
  type AssetTranslationInput,
  adminUrl,
  api,
  type ContentEntryDetail,
  type ContentType,
  type FormTranslation,
  type FormTranslationContent,
  type LocaleUsage,
  type PreviewLink,
  type SiteLocale,
  type SiteLocaleInput,
  type TermTranslation,
  type TermTranslationInput,
  type UpdateSiteLocaleInput,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';
import { invalidateTypeEntries } from './useContent';

const managedPath = (siteId: string, suffix = '') =>
  `/admin/sites-management/${siteId}/locales${suffix}`;

/**
 * The site's languages in display order, for anyone who works on the site.
 * Content editors, lists and translation rows read them from here.
 */
export function useSiteLocales(siteId: string) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: queryKeys.siteLocales(siteId),
    queryFn: ({ signal }) =>
      api.get<SiteLocale[]>(adminUrl(siteId, '/locales'), { signal }),
    enabled: Boolean(siteId) && isAuthenticated,
    staleTime: 60_000,
  });
}

export function useManagedSiteLocales(siteId: string) {
  return useQuery({
    queryKey: queryKeys.managedSiteLocales(siteId),
    queryFn: ({ signal }) =>
      api.get<SiteLocale[]>(managedPath(siteId), { signal }),
    enabled: Boolean(siteId),
  });
}

export function useSiteLocaleMutations(siteId: string) {
  const queryClient = useQueryClient();
  const refresh = () => {
    void queryClient.invalidateQueries({
      queryKey: queryKeys.managedSiteLocales(siteId),
    });
    void queryClient.invalidateQueries({
      queryKey: queryKeys.siteLocales(siteId),
    });
    // Lists, counts and the translations of entries follow the languages.
    invalidateTypeEntries(queryClient, siteId);
    void queryClient.invalidateQueries({ queryKey: ['content-entries'] });
    void queryClient.invalidateQueries({ queryKey: ['content-count', siteId] });
    void queryClient.invalidateQueries({ queryKey: ['translations'] });
  };

  return {
    create: useMutation({
      mutationFn: (input: SiteLocaleInput) =>
        api.post<SiteLocale>(managedPath(siteId), input),
      onSuccess: refresh,
    }),
    update: useMutation({
      mutationFn: ({
        code,
        input,
      }: {
        code: string;
        input: UpdateSiteLocaleInput;
      }) =>
        api.patch<SiteLocale>(
          managedPath(siteId, `/${encodeURIComponent(code)}`),
          input,
        ),
      onSuccess: refresh,
    }),
    makeDefault: useMutation({
      mutationFn: (code: string) =>
        api.post<SiteLocale[]>(
          managedPath(siteId, `/${encodeURIComponent(code)}/make-default`),
        ),
      onSuccess: refresh,
    }),
    remove: useMutation({
      mutationFn: (code: string) =>
        api.delete(managedPath(siteId, `/${encodeURIComponent(code)}`)),
      onSuccess: refresh,
    }),
  };
}

export function fetchLocaleUsage(siteId: string, code: string) {
  return api.get<LocaleUsage>(
    managedPath(siteId, `/${encodeURIComponent(code)}/usage`),
  );
}

export function useUpdateContentTypeSettings() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      typeKey,
      input,
    }: {
      siteId: string;
      typeKey: string;
      input: {
        is_localized?: boolean;
        bylines_enabled?: boolean;
        preview_path?: string;
      };
    }) =>
      api.patch<ContentType>(
        adminUrl(siteId, `/content-types/${typeKey}/settings`),
        input,
      ),
    onSuccess: (_, { siteId, typeKey }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.contentTypes(siteId),
      });
      void queryClient.invalidateQueries({
        queryKey: ['content-type', siteId, typeKey],
      });
      // Entries carry the type and whether they can be previewed.
      invalidateTypeEntries(queryClient, siteId, typeKey);
    },
  });
}

export function useCreateTranslation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      typeKey,
      entryId,
      locale,
    }: {
      siteId: string;
      typeKey: string;
      entryId: string;
      locale: string;
    }) =>
      api.post<ContentEntryDetail>(
        adminUrl(siteId, `/content/${typeKey}/${entryId}/translations`),
        { locale },
      ),
    onSuccess: (detail, { siteId, typeKey }) => {
      queryClient.setQueryData(
        queryKeys.contentEntry(siteId, typeKey, detail.entry.id),
        detail,
      );
      // Every entry of the group lists its translations.
      invalidateTypeEntries(queryClient, siteId, typeKey);
      void queryClient.invalidateQueries({ queryKey: ['content-entries'] });
      void queryClient.invalidateQueries({
        queryKey: queryKeys.contentDashboard(siteId),
      });
      void queryClient.invalidateQueries({
        queryKey: ['content-count', siteId],
      });
    },
  });
}

/** Mints a ten-minute preview link for an entry's newest version. */
export function createPreviewLink(
  siteId: string,
  typeKey: string,
  entryId: string,
) {
  return api.post<PreviewLink>(
    adminUrl(siteId, `/content/${typeKey}/${entryId}/preview`),
  );
}

/** Translates an entry document with the AI plugin; nothing is saved. */
export function translateEntryWithAI(
  siteId: string,
  request: AITranslateRequest,
) {
  return api.post<AITranslateResponse>(
    adminUrl(siteId, '/ai/translate'),
    request,
  );
}

/** Translates short labels with the AI plugin; nothing is saved. */
export function translateStringsWithAI(
  siteId: string,
  request: AITranslateStringsRequest,
) {
  return api.post<AITranslateStringsResponse>(
    adminUrl(siteId, '/ai/translate-strings'),
    request,
  );
}

type TranslationKind = 'term' | 'asset' | 'form';

type TranslationRecord = {
  term: TermTranslation;
  asset: AssetTranslation;
  form: FormTranslation;
};

type TranslationInput = {
  term: TermTranslationInput;
  asset: AssetTranslationInput;
  form: FormTranslationContent;
};

/**
 * Where a term, asset or form keeps its translations. A term is addressed
 * through its taxonomy, so its `id` is `taxonomyKey/termId`.
 */
function translationsPath(kind: TranslationKind, siteId: string, id: string) {
  switch (kind) {
    case 'term': {
      const [taxonomyKey, termId] = id.split('/');
      return adminUrl(
        siteId,
        `/taxonomies/${taxonomyKey}/terms/${termId}/translations`,
      );
    }
    case 'asset':
      return adminUrl(siteId, `/assets/${id}/translations`);
    case 'form':
      return adminUrl(siteId, `/forms/${id}/translations`);
  }
}

export function useTranslations<K extends TranslationKind>(
  kind: K,
  siteId: string,
  id: string,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: queryKeys.translations(kind, siteId, id),
    queryFn: ({ signal }) =>
      api.get<TranslationRecord[K][]>(translationsPath(kind, siteId, id), {
        signal,
      }),
    enabled:
      Boolean(siteId && id) && isAuthenticated && options?.enabled !== false,
  });
}

export function useTranslationMutations<K extends TranslationKind>(
  kind: K,
  siteId: string,
  id: string,
) {
  const queryClient = useQueryClient();
  const refresh = () =>
    queryClient.invalidateQueries({
      queryKey: queryKeys.translations(kind, siteId, id),
    });
  const localePath = (locale: string) =>
    `${translationsPath(kind, siteId, id)}/${encodeURIComponent(locale)}`;

  return {
    save: useMutation({
      mutationFn: ({
        locale,
        input,
      }: {
        locale: string;
        input: TranslationInput[K];
      }) => api.put<TranslationRecord[K]>(localePath(locale), input),
      onSuccess: refresh,
    }),
    remove: useMutation({
      mutationFn: (locale: string) => api.delete(localePath(locale)),
      onSuccess: refresh,
    }),
  };
}
