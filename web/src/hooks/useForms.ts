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
  type EmailTestResult,
  type Form,
  type FormEmail,
  type FormEmailDraft,
  type FormEmailOptions,
  type FormExportColumns,
  type FormResponse,
  type FormResponseFilters,
  type FormSchema,
  type PaginatedResponse,
  type RenderedEmail,
  withQuery,
} from '@/lib/api';
import { saveFile } from '@/lib/download';
import { answerFilterParams } from '@/lib/formAnswerFilters';
import { queryKeys } from '@/lib/queryKeys';

export interface FormInput {
  name: string;
  slug?: string;
  description?: string;
  is_active: boolean;
  schema: FormSchema;
  email?: FormEmail;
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

function responseFilterQuery({
  answers,
  filter,
  ...query
}: FormResponseFilters) {
  return {
    ...query,
    status: filter === 'unread' ? 'unread' : undefined,
    ...answerFilterParams(answers),
  };
}

export function useFormResponses(
  siteId: string,
  formId: string,
  params: FormResponseFilters & {
    limit: number;
    offset: number;
    /** Set to leave spam out, or to see only spam. */
    spam?: boolean;
  },
  enabled = true,
) {
  return useQuery({
    queryKey: [...responsesKey, { siteId, formId, ...params }],
    queryFn: () =>
      api.getPaginated<FormResponse>(
        withQuery(
          adminUrl(siteId, `/forms/${formId}/responses`),
          responseFilterQuery(params),
        ),
      ),
    enabled: enabled && !!siteId && !!formId,
    // Keep the current page on screen while the next page or search loads.
    placeholderData: keepPreviousData,
  });
}

/** Downloads the matching responses as CSV. The server leaves spam out. */
export function useExportFormResponses(siteId: string, form: Form) {
  return useMutation({
    mutationFn: async ({
      filters,
      columns,
    }: {
      filters: FormResponseFilters;
      columns: FormExportColumns;
    }) => {
      const file = await api.download(
        withQuery(adminUrl(siteId, `/forms/${form.id}/responses/export`), {
          ...responseFilterQuery(filters),
          fields: columns.fields.join(','),
          include: columns.include.join(','),
        }),
      );
      saveFile(file, `${form.slug}-responses.csv`);
    },
  });
}

/** One response, for a link to it that may point past the loaded page. */
export function useFormResponse(
  siteId: string,
  formId: string,
  responseId: string | null,
) {
  return useQuery({
    queryKey: ['form-response', siteId, formId, responseId],
    queryFn: () =>
      api.get<FormResponse>(
        adminUrl(siteId, `/forms/${formId}/responses/${responseId}`),
      ),
    enabled: !!siteId && !!formId && !!responseId,
  });
}

/** Who the site's forms can notify, and the address their emails come from. */
export function useFormEmailOptions(siteId: string) {
  return useQuery({
    queryKey: [...queryKeys.formEmailOptions, siteId],
    queryFn: () =>
      api.get<FormEmailOptions>(adminUrl(siteId, '/forms/email/options')),
    enabled: !!siteId,
  });
}

export function usePreviewFormEmail(siteId: string) {
  return useMutation({
    mutationFn: (draft: FormEmailDraft) =>
      api.post<RenderedEmail>(adminUrl(siteId, '/forms/email/preview'), draft),
  });
}

/** Sends one of a form's emails to the signed-in user, as it is on screen. */
export function useTestFormEmail(siteId: string) {
  return useMutation({
    mutationFn: (draft: FormEmailDraft) =>
      api.post<EmailTestResult>(adminUrl(siteId, '/forms/email/test'), draft),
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
