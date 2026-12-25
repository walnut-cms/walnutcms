import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useCallback } from 'react';
import {
  adminUrl,
  api,
  type Form,
  type FormResponse,
  type FormResponseReadFilter,
  type FormSchema,
  type PaginatedResponse,
  withQuery,
} from '@/lib/api';

export interface FormInput {
  name: string;
  slug?: string;
  description?: string;
  is_active: boolean;
  schema: FormSchema;
}

const formsKey = (siteId: string) => ['forms', siteId] as const;
const formKey = (siteId: string, formId: string | undefined) =>
  ['form', siteId, formId] as const;
const responsesKey = ['form-responses'] as const;

export function useForms(siteId: string) {
  return useQuery({
    queryKey: formsKey(siteId),
    queryFn: () => api.get<Form[]>(adminUrl(siteId, '/forms')),
    enabled: !!siteId,
  });
}

export function useForm(siteId: string, formId: string | undefined) {
  return useQuery({
    queryKey: formKey(siteId, formId),
    queryFn: () => api.get<Form>(adminUrl(siteId, `/forms/${formId}`)),
    enabled: !!siteId && !!formId,
  });
}

/** Creates a form, or updates it when `formId` is set. */
export function useSaveForm(siteId: string, formId: string | undefined) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: FormInput) =>
      formId
        ? api.put<Form>(adminUrl(siteId, `/forms/${formId}`), input)
        : api.post<Form>(adminUrl(siteId, '/forms'), input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: formsKey(siteId) });
      if (formId) {
        queryClient.invalidateQueries({ queryKey: formKey(siteId, formId) });
      }
    },
  });
}

export function useSetFormActive(siteId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ formId, isActive }: { formId: string; isActive: boolean }) =>
      api.put<Form>(adminUrl(siteId, `/forms/${formId}`), {
        is_active: isActive,
      }),
    onSuccess: (_form, { formId }) => {
      queryClient.invalidateQueries({ queryKey: formsKey(siteId) });
      queryClient.invalidateQueries({ queryKey: formKey(siteId, formId) });
    },
  });
}

export function useDeleteForm(siteId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (formId: string) =>
      api.delete(adminUrl(siteId, `/forms/${formId}`)),
    onSuccess: (_result, formId) => {
      queryClient.invalidateQueries({ queryKey: formsKey(siteId) });
      queryClient.removeQueries({ queryKey: formKey(siteId, formId) });
    },
  });
}

export function useFormResponses(
  siteId: string,
  formId: string,
  params: {
    limit: number;
    offset: number;
    search: string;
    filter: FormResponseReadFilter;
    /** Only responses submitted in this site language. */
    locale?: string;
  },
) {
  const { filter, ...query } = params;
  return useQuery({
    queryKey: [...responsesKey, { siteId, formId, ...params }],
    queryFn: () =>
      api.getPaginated<FormResponse>(
        withQuery(adminUrl(siteId, `/forms/${formId}/responses`), {
          ...query,
          status: filter === 'unread' ? 'unread' : undefined,
        }),
      ),
    enabled: !!siteId && !!formId,
    // Keep the current page on screen while the next page or search loads.
    placeholderData: keepPreviousData,
  });
}

/** Refetches every response list, for when the cached rows went stale on
 * purpose, such as responses read while their dialog was open. */
export function useRefreshFormResponses() {
  const queryClient = useQueryClient();
  return useCallback(
    () => queryClient.invalidateQueries({ queryKey: responsesKey }),
    [queryClient],
  );
}

export function useDeleteFormResponse(siteId: string, formId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (responseId: string) =>
      api.delete(adminUrl(siteId, `/forms/${formId}/responses/${responseId}`)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: responsesKey });
      // Response counts on the form list change with every delete.
      queryClient.invalidateQueries({ queryKey: formsKey(siteId) });
    },
  });
}

export function useBulkDeleteFormResponses(siteId: string, formId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (ids: string[]) =>
      api.deleteWithBody<{ deleted: number }>(
        adminUrl(siteId, `/forms/${formId}/responses/bulk`),
        { ids },
      ),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: responsesKey });
      // Response counts on the form list change with every delete.
      queryClient.invalidateQueries({ queryKey: formsKey(siteId) });
    },
  });
}

/**
 * Which responses to mark: specific ones, or every response of the form.
 * `refreshLists` refetches the response lists afterwards; leave it off when
 * marking the response that is open, so it stays on screen in the unread view.
 */
export type SetFormResponsesReadInput = (
  | { ids: string[]; all?: never }
  | { all: true; ids?: never }
) & { read: boolean; refreshLists?: boolean };

export function useSetFormResponsesRead(siteId: string, formId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ ids, all, read }: SetFormResponsesReadInput) =>
      api.put<{ updated: number }>(
        adminUrl(siteId, `/forms/${formId}/responses/read`),
        all ? { all, read } : { ids, read },
      ),
    // Restyle the rows straight away instead of waiting for a refetch.
    onMutate: ({ ids, all, read }) => {
      const marked = all ? undefined : new Set(ids);
      const readAt = read ? new Date().toISOString() : null;
      queryClient.setQueriesData<PaginatedResponse<FormResponse>>(
        { queryKey: responsesKey },
        (current) =>
          current && {
            ...current,
            items: current.items.map((item) =>
              item.form_id === formId &&
              (!marked || marked.has(item.id)) &&
              Boolean(item.read_at) !== read
                ? { ...item, read_at: readAt }
                : item,
            ),
          },
      );
    },
    onSettled: (_result, error, { refreshLists }) => {
      if (refreshLists || error) {
        queryClient.invalidateQueries({ queryKey: responsesKey });
      }
      // Unread counts on the form and the form list change with every update.
      queryClient.invalidateQueries({ queryKey: formsKey(siteId) });
      queryClient.invalidateQueries({ queryKey: formKey(siteId, formId) });
    },
  });
}
