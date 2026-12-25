import { CaretDown, WarningCircle } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Card, CardContent } from '@/components/ui/card';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import { Separator } from '@/components/ui/separator';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { i18n } from '@/i18n';
import type { PluginDetail, PluginSummary } from '@/lib/api';
import { sentenceCase } from '@/lib/format';
import { cn } from '@/lib/utils';
import { BackupPluginSummary } from './BackupPluginSummary';
import { EmailPluginConfig } from './EmailPluginConfig';
import { OpenAIPluginConfig } from './OpenAIPluginConfig';
import { getStatusTone, PluginFailureNotice, PluginIcon } from './PluginStatus';

/**
 * The form labels of each built-in plugin's config fields, by plugin ID, so
 * the missing-configuration notice names fields the way the form does.
 */
const CONFIG_FIELD_LABELS: Record<string, Record<string, () => string>> = {
  'email.aws_ses': {
    region: () => i18n.t('plugins:email.region'),
    from_email: () => i18n.t('plugins:email.fromEmail'),
    from_name: () => i18n.t('plugins:email.fromName'),
    access_key_id: () => i18n.t('plugins:email.accessKeyId'),
    secret_access_key: () => i18n.t('plugins:email.secretAccessKey'),
  },
  'ai.openai': {
    api_key: () => i18n.t('plugins:openai.apiKey'),
    model: () => i18n.t('plugins:openai.model'),
  },
};

function configFieldLabel(pluginId: string, field: string) {
  const labels = CONFIG_FIELD_LABELS[pluginId];
  return labels && Object.hasOwn(labels, field)
    ? labels[field]()
    : sentenceCase(field.replaceAll('_', ' '));
}

function PluginConfiguration({
  plugin,
  detail,
  loading,
}: {
  plugin: PluginSummary;
  detail: PluginDetail | null;
  loading: boolean;
}) {
  // Config forms seed their drafts from the loaded detail, so they remount
  // once it arrives.
  const draftKey = detail?.id ?? 'pending';
  switch (plugin.id) {
    case 'email.aws_ses':
      return (
        <EmailPluginConfig
          key={draftKey}
          detail={detail ?? undefined}
          loading={loading}
        />
      );
    case 'ai.openai':
      return (
        <OpenAIPluginConfig
          key={draftKey}
          detail={detail ?? undefined}
          loading={loading}
        />
      );
    case 'backup.object_storage':
      return <BackupPluginSummary detail={detail} />;
    default:
      return null;
  }
}

export function BuiltinPluginCard({
  plugin,
  detail,
  detailLoading,
  expanded,
  onToggleExpanded,
  onToggleEnabled,
  toggling,
}: {
  plugin: PluginSummary;
  /** Loaded detail for this plugin, only while expanded. */
  detail: PluginDetail | null;
  detailLoading: boolean;
  expanded: boolean;
  onToggleExpanded: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  toggling: boolean;
}) {
  const { t } = useTranslation('plugins');
  const tone = getStatusTone(plugin);
  const capabilities = detail?.capabilities ?? plugin.capabilities;

  return (
    <Card
      className={cn(
        'group transition-[border-color] duration-200',
        expanded ? 'border-border' : 'border-border/50 hover:border-border',
      )}
    >
      <CardContent
        className={cn(
          'p-0 transition-colors sm:p-0',
          expanded ? 'bg-muted/20 dark:bg-muted/20' : 'group-hover:bg-muted/10',
        )}
      >
        <button
          type="button"
          onClick={onToggleExpanded}
          className="w-full flex items-center gap-4 px-5 py-4 text-left"
        >
          <div className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-border bg-card text-muted-foreground">
            <PluginIcon plugin={plugin} />
          </div>
          <div className="flex-1 min-w-0">
            <p className="font-medium">{plugin.name}</p>
            <p className="text-sm text-muted-foreground truncate">
              {plugin.description}
            </p>
          </div>
          <div className="flex items-center gap-3 shrink-0">
            <StatusBadge tone={tone.tone}>{tone.label}</StatusBadge>
            <CaretDown
              className={cn(
                'h-4 w-4 text-muted-foreground transition-transform duration-200',
                expanded && 'rotate-180',
              )}
            />
          </div>
        </button>

        {expanded && (
          <div className="px-5 pb-5 space-y-5">
            <Separator />

            <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
              <div className="flex items-center gap-3">
                <Switch
                  id={`toggle-${plugin.id}`}
                  checked={plugin.enabled}
                  onCheckedChange={onToggleEnabled}
                  disabled={toggling}
                />
                <Label
                  htmlFor={`toggle-${plugin.id}`}
                  className="cursor-pointer"
                >
                  {t('card.enabled')}
                </Label>
              </div>

              <Separator
                orientation="vertical"
                className="h-5 hidden sm:block"
              />

              <div className="flex items-center gap-4 text-sm">
                {/* A disabled plugin has no runtime or health to report:
                    both would only repeat "disabled". */}
                {plugin.enabled && (
                  <>
                    <span className="text-muted-foreground">
                      {t('card.runtime')}{' '}
                      <span className="text-foreground">
                        {sentenceCase(
                          detail?.runtime_state ??
                            plugin.runtime_state ??
                            'idle',
                        )}
                      </span>
                    </span>
                    <span className="text-muted-foreground">
                      {t('card.health')}{' '}
                      <span className="text-foreground">
                        {sentenceCase(
                          detail?.health_status ??
                            plugin.health_status ??
                            'unknown',
                        )}
                      </span>
                    </span>
                  </>
                )}
                {capabilities && (
                  <span className="text-muted-foreground hidden md:inline">
                    {t('card.capabilities')}{' '}
                    <span className="text-foreground">
                      {capabilities.join(', ')}
                    </span>
                  </span>
                )}
              </div>
            </div>

            {detail && <PluginFailureNotice plugin={detail} />}

            {!!detail?.config_status.missing.length && (
              <Notice tone="warning">
                <WarningCircle />
                <p>
                  {t('card.missingConfig', {
                    fields: detail.config_status.missing
                      .map((field) => configFieldLabel(plugin.id, field))
                      .join(', '),
                  })}
                </p>
              </Notice>
            )}

            <PluginConfiguration
              plugin={plugin}
              detail={detail}
              loading={detailLoading}
            />
          </div>
        )}
      </CardContent>
    </Card>
  );
}
