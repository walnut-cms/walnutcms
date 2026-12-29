import { type Icon, Plugs, PlugsConnected, Plus } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { BuiltinPluginCard } from '@/components/plugins/BuiltinPluginCard';
import { ImportJobDialog } from '@/components/plugins/ImportJobDialog';
import { InstallSidecarDialog } from '@/components/plugins/InstallSidecarDialog';
import { PluginRunnerNotice } from '@/components/plugins/PluginRunnerNotice';
import { notifyPluginStateSaved } from '@/components/plugins/PluginStatus';
import { pluginConfigError } from '@/components/plugins/pluginConfigFields';
import { SidecarPermissionsDialog } from '@/components/plugins/SidecarPermissionsDialog';
import { SidecarPluginCard } from '@/components/plugins/SidecarPluginCard';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import {
  Page,
  PageDescription,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import {
  Tabs,
  TabsContent,
  TabsCount,
  TabsList,
  TabsTrigger,
} from '@/components/ui/tabs';
import {
  isSidecarBusy,
  useCanManagePlugins,
  useDeleteSidecar,
  usePluginDetail,
  usePlugins,
  useTogglePlugin,
} from '@/hooks/usePlugins';
import { errorMessage } from '@/lib/utils';

function PluginsEmptyState({
  icon: EmptyIcon,
  title,
  description,
}: {
  icon: Icon;
  title: string;
  description: string;
}) {
  return (
    <EmptyState>
      <EmptyStateIcon>
        <EmptyIcon />
      </EmptyStateIcon>
      <EmptyStateTitle>{title}</EmptyStateTitle>
      <EmptyStateDescription>{description}</EmptyStateDescription>
    </EmptyState>
  );
}

export function Plugins() {
  const { t } = useTranslation(['plugins', 'common']);
  const canManage = useCanManagePlugins();
  const [expandedPluginId, setExpandedPluginId] = useState<string | null>(
    'email.aws_ses',
  );
  const [installSidecarOpen, setInstallSidecarOpen] = useState(false);
  const [deleteSidecarId, setDeleteSidecarId] = useState<string | null>(null);
  const [importPluginId, setImportPluginId] = useState<string | null>(null);
  // Remounts the import dialog on every open so its form starts fresh.
  const [importDialogKey, setImportDialogKey] = useState(0);
  const [permissionsPluginId, setPermissionsPluginId] = useState<string | null>(
    null,
  );
  const [permissionsDialogKey, setPermissionsDialogKey] = useState(0);

  const { data: plugins = [], isLoading } = usePlugins();
  const { data: pluginDetail, isLoading: pluginLoading } =
    usePluginDetail(expandedPluginId);
  const togglePlugin = useTogglePlugin();
  const deleteSidecar = useDeleteSidecar();

  if (!canManage) {
    return (
      <Page>
        <PageHeading>
          <PageTitle>{t('page.title')}</PageTitle>
          <PageDescription>{t('page.superAdminOnly')}</PageDescription>
        </PageHeading>
      </Page>
    );
  }

  const builtinPlugins = plugins.filter((plugin) => plugin.kind === 'builtin');
  const sidecarPlugins = plugins.filter((plugin) => plugin.kind === 'sidecar');
  const importPlugin = sidecarPlugins.find(
    (plugin) => plugin.id === importPluginId,
  );
  const permissionsPlugin = sidecarPlugins.find(
    (plugin) => plugin.id === permissionsPluginId,
  );

  const setEnabled = (pluginId: string, enabled: boolean) =>
    togglePlugin.mutate(
      { pluginId, enabled },
      {
        onSuccess: (detail) =>
          notifyPluginStateSaved(detail, t('page.stateUpdated')),
        onError: (error: Error) =>
          toast.error(pluginConfigError(pluginId, error)),
      },
    );

  const uninstallSidecar = (pluginId: string) =>
    deleteSidecar.mutate(pluginId, {
      onSuccess: () => {
        setDeleteSidecarId(null);
        toast.success(t('page.sidecarRemoved'));
      },
      onError: (error: Error) => toast.error(errorMessage(error)),
    });

  const openImport = (pluginId: string) => {
    setImportDialogKey((key) => key + 1);
    setImportPluginId(pluginId);
  };

  const openPermissions = (pluginId: string) => {
    setPermissionsDialogKey((key) => key + 1);
    setPermissionsPluginId(pluginId);
  };

  return (
    <Page>
      <PageHeading>
        <PageTitle>{t('page.title')}</PageTitle>
        <PageDescription>{t('page.description')}</PageDescription>
      </PageHeading>

      <Tabs defaultValue="builtin">
        <TabsList>
          <TabsTrigger value="builtin">
            {t('page.builtin')}
            <TabsCount>{builtinPlugins.length}</TabsCount>
          </TabsTrigger>
          <TabsTrigger value="sidecar">
            {t('page.sidecar')}
            <TabsCount>{sidecarPlugins.length}</TabsCount>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="builtin" className="space-y-3 mt-6">
          {isLoading ? (
            <p className="text-sm text-muted-foreground py-8 text-center">
              {t('page.loading')}
            </p>
          ) : builtinPlugins.length === 0 ? (
            <PluginsEmptyState
              icon={PlugsConnected}
              title={t('page.noBuiltin')}
              description={t('page.noBuiltinHint')}
            />
          ) : (
            builtinPlugins.map((plugin) => {
              const expanded = expandedPluginId === plugin.id;
              return (
                <BuiltinPluginCard
                  key={plugin.id}
                  plugin={plugin}
                  detail={
                    expanded && pluginDetail?.id === plugin.id
                      ? pluginDetail
                      : null
                  }
                  detailLoading={pluginLoading}
                  expanded={expanded}
                  onToggleExpanded={() =>
                    setExpandedPluginId(expanded ? null : plugin.id)
                  }
                  onToggleEnabled={(enabled) => setEnabled(plugin.id, enabled)}
                  toggling={togglePlugin.isPending}
                />
              );
            })
          )}
        </TabsContent>

        <TabsContent value="sidecar" className="mt-6 space-y-4">
          <div className="flex items-center justify-between">
            <p className="text-sm text-muted-foreground">
              {t('page.sidecarIntro')}
            </p>
            <Button size="sm" onClick={() => setInstallSidecarOpen(true)}>
              <Plus className="h-4 w-4" />
              {t('page.install')}
            </Button>
          </div>

          <PluginRunnerNotice
            activePlugins={sidecarPlugins
              .filter(isSidecarBusy)
              .map((plugin) => plugin.name)}
          />

          {sidecarPlugins.length === 0 ? (
            <PluginsEmptyState
              icon={Plugs}
              title={t('page.noSidecar')}
              description={t('page.noSidecarHint')}
            />
          ) : (
            <div className="space-y-3">
              {sidecarPlugins.map((plugin) => (
                <SidecarPluginCard
                  key={plugin.id}
                  plugin={plugin}
                  onToggleEnabled={(enabled) => setEnabled(plugin.id, enabled)}
                  toggling={togglePlugin.isPending}
                  onUninstall={() => setDeleteSidecarId(plugin.id)}
                  onStartImport={() => openImport(plugin.id)}
                  onReviewPermissions={() => openPermissions(plugin.id)}
                />
              ))}
            </div>
          )}
        </TabsContent>
      </Tabs>

      <InstallSidecarDialog
        open={installSidecarOpen}
        onOpenChange={setInstallSidecarOpen}
        onInstalled={(plugin) => {
          if (plugin.approval_state === 'pending') {
            openPermissions(plugin.id);
          }
        }}
      />

      <SidecarPermissionsDialog
        key={`permissions-${permissionsDialogKey}`}
        plugin={permissionsPlugin}
        onClose={() => setPermissionsPluginId(null)}
      />

      <ImportJobDialog
        key={`import-${importDialogKey}`}
        plugin={importPlugin}
        onClose={() => setImportPluginId(null)}
      />

      <AlertDialog
        open={!!deleteSidecarId}
        onOpenChange={(open) => !open && setDeleteSidecarId(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('page.uninstallTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('page.uninstallDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() =>
                deleteSidecarId && uninstallSidecar(deleteSidecarId)
              }
            >
              {t('page.uninstall')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Page>
  );
}
