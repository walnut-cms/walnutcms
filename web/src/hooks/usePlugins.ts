import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import {
  api,
  type PluginDetail,
  type PluginJob,
  type PluginRunnerStatus,
  type PluginRunSummary,
  type PluginSummary,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

/** The AI plugin's health rides on the sites bootstrap payload. */
const AI_PLUGIN_ID = 'ai.openai';

/** One plugin for every email provider; the ID predates the second one. */
export const EMAIL_PLUGIN_ID = 'email.aws_ses';

export const isActiveJob = (job: PluginJob) =>
  job.status === 'pending' || job.status === 'running';

export const isActiveRun = (run: PluginRunSummary) =>
  run.status === 'assigned' ||
  run.status === 'running' ||
  run.status === 'stopping';

const pluginJobsKey = (pluginId: string) => ['plugin-jobs', pluginId] as const;

/** Whether a sidecar is busy or about to be: it has a run, a job that a run
 * will pick up once a runner syncs, or it is an enabled service the runner
 * will start, whether for its first run or to retry after a crash. */
export const isSidecarBusy = (plugin: PluginSummary) =>
  plugin.kind === 'sidecar' &&
  (!!plugin.active_run ||
    !!plugin.has_active_job ||
    plugin.runtime_state === 'running' ||
    (plugin.lifecycle === 'service' &&
      plugin.enabled &&
      plugin.approval_state === 'approved'));

/** Plugin management is limited to super admins. */
export function useCanManagePlugins() {
  const { user } = useAuth();
  return user?.role === 'super_admin';
}

export function usePlugins() {
  const canManage = useCanManagePlugins();
  return useQuery({
    queryKey: queryKeys.plugins,
    queryFn: () => api.get<PluginSummary[]>('/admin/plugins'),
    enabled: canManage,
    // Poll while a sidecar has a run or a job waiting for one, so the badge
    // and migration progress stay live.
    refetchInterval: (query) =>
      query.state.data?.some(isSidecarBusy) ? 5_000 : false,
  });
}

export function usePluginDetail(pluginId: string | null) {
  const canManage = useCanManagePlugins();
  return useQuery({
    queryKey: queryKeys.plugin(pluginId),
    queryFn: () => api.get<PluginDetail>(`/admin/plugins/${pluginId}`),
    enabled: canManage && !!pluginId,
  });
}

/** A runner that was just turned on needs a moment to connect. */
export const RUNNER_STARTUP_MS = 60_000;

/** `startedAt` is when the services were turned on here, if they were. */
export function usePluginRunnerStatus(startedAt = 0) {
  const canManage = useCanManagePlugins();
  return useQuery({
    queryKey: queryKeys.pluginRunner,
    queryFn: () => api.get<PluginRunnerStatus>('/admin/plugins/runner'),
    enabled: canManage,
    refetchInterval: ({ state: { data } }) =>
      !data?.online && Date.now() - startedAt < RUNNER_STARTUP_MS
        ? 3_000
        : 30_000,
  });
}

/** Starts or stops the services that run sidecar plugins. */
export function useSetPluginServices() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (enabled: boolean) =>
      api.put<PluginRunnerStatus>('/admin/plugins/runner', { enabled }),
    onSuccess: (status) =>
      queryClient.setQueryData(queryKeys.pluginRunner, status),
  });
}

/** The latest runs of a sidecar, polled while one is active or while
 * `busy` says a run is expected (a job is waiting for one). */
export function usePluginRuns(pluginId: string, busy = false) {
  return useQuery({
    queryKey: queryKeys.pluginRuns(pluginId),
    queryFn: () =>
      api.get<PluginRunSummary[]>(`/admin/plugins/${pluginId}/runs`),
    refetchInterval: (query) =>
      busy || query.state.data?.some(isActiveRun) ? 5_000 : false,
  });
}

function useInvalidatePlugin() {
  const queryClient = useQueryClient();
  return (pluginId: string) => {
    queryClient.invalidateQueries({ queryKey: queryKeys.plugins });
    queryClient.invalidateQueries({ queryKey: queryKeys.plugin(pluginId) });
    if (pluginId === AI_PLUGIN_ID) {
      queryClient.invalidateQueries({ queryKey: queryKeys.sites });
    }
    if (pluginId === EMAIL_PLUGIN_ID) {
      queryClient.invalidateQueries({ queryKey: queryKeys.siteEmail });
      queryClient.invalidateQueries({ queryKey: queryKeys.formEmailOptions });
    }
  };
}

export function useTogglePlugin() {
  const invalidatePlugin = useInvalidatePlugin();
  return useMutation({
    mutationFn: ({
      pluginId,
      enabled,
    }: {
      pluginId: string;
      enabled: boolean;
    }) => api.put<PluginDetail>(`/admin/plugins/${pluginId}`, { enabled }),
    onSuccess: (_, { pluginId }) => invalidatePlugin(pluginId),
  });
}

/** Grants every permission the sidecar asked for. `permissions` repeats the
 * list the admin reviewed so a changed package cannot be approved blindly. */
export function useApproveSidecar() {
  const invalidatePlugin = useInvalidatePlugin();
  return useMutation({
    mutationFn: ({
      pluginId,
      permissions,
      enable,
    }: {
      pluginId: string;
      permissions: string[];
      enable: boolean;
    }) =>
      api.post<PluginDetail>(`/admin/plugins/${pluginId}/approve`, {
        permissions,
        enable,
      }),
    onSuccess: (_, { pluginId }) => invalidatePlugin(pluginId),
    // A 409 approval_mismatch means the request changed; reload it.
    onError: (_, { pluginId }) => invalidatePlugin(pluginId),
  });
}

/** Withdraws every grant, disables the sidecar, and stops its runs. */
export function useRevokeSidecar() {
  const invalidatePlugin = useInvalidatePlugin();
  return useMutation({
    mutationFn: (pluginId: string) =>
      api.post<PluginDetail>(`/admin/plugins/${pluginId}/revoke`),
    onSuccess: (_, pluginId) => invalidatePlugin(pluginId),
  });
}

export function useSavePluginConfig(pluginId: string) {
  const invalidatePlugin = useInvalidatePlugin();
  return useMutation({
    mutationFn: (config: Record<string, unknown>) =>
      api.put<PluginDetail>(`/admin/plugins/${pluginId}/config`, config),
    onSuccess: () => invalidatePlugin(pluginId),
  });
}

export function useInstallSidecar() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ file, siteId }: { file: File; siteId: string }) => {
      const formData = new FormData();
      formData.append('package', file);
      formData.append('site_id', siteId);
      return api.upload<PluginDetail>(
        '/admin/plugins/sidecars/install',
        formData,
      );
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.plugins });
    },
  });
}

export function useDeleteSidecar() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (pluginId: string) => api.delete(`/admin/plugins/${pluginId}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.plugins });
    },
  });
}

export function usePluginJobs(pluginId: string) {
  return useQuery({
    queryKey: pluginJobsKey(pluginId),
    queryFn: () => api.get<PluginJob[]>(`/admin/plugins/${pluginId}/jobs`),
    // Poll while a job is queued or running so the outcome shows up.
    refetchInterval: (query) =>
      query.state.data?.some(isActiveJob) ? 5_000 : false,
  });
}

export function useCancelPluginJob(pluginId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (jobId: string) =>
      api.delete(`/admin/plugins/${pluginId}/jobs/${jobId}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: pluginJobsKey(pluginId) });
      queryClient.invalidateQueries({ queryKey: queryKeys.plugins });
    },
  });
}

export function useStartPluginImport() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      pluginId,
      formData,
    }: {
      pluginId: string;
      formData: FormData;
    }) => api.upload<PluginJob>(`/admin/plugins/${pluginId}/jobs`, formData),
    onSuccess: (_, { pluginId }) => {
      queryClient.invalidateQueries({ queryKey: pluginJobsKey(pluginId) });
      // A job plugin's run starts for the new job; pick it up promptly.
      queryClient.invalidateQueries({ queryKey: queryKeys.plugins });
    },
  });
}
