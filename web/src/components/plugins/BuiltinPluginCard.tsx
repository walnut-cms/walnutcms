import { CaretDown, WarningCircle } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card, CardContent } from '@/components/ui/card';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import { Separator } from '@/components/ui/separator';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import type { PluginDetail, PluginSummary } from '@/lib/api';
import { sentenceCase } from '@/lib/format';
import { cn } from '@/lib/utils';
import { BackupPluginSummary } from './BackupPluginSummary';
import { EmailPluginConfig } from './EmailPluginConfig';
import { OpenAIPluginConfig } from './OpenAIPluginConfig';
import { getStatusTone, PluginFailureNotice, PluginIcon } from './PluginStatus';
import {
  configFieldList,
  type EmailProvider,
  missingEmailFields,
} from './pluginConfigFields';

function PluginConfiguration({
  plugin,
  detail,
  loading,
  onEmailProviderChange,
}: {
  plugin: PluginSummary;
  detail: PluginDetail | null;
  loading: boolean;
  onEmailProviderChange: (provider: EmailProvider) => void;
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
          onProviderChange={onEmailProviderChange}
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
  const [emailProvider, setEmailProvider] = useState<EmailProvider>();
  const { is_configured: configured, missing: savedMissing } = (
    detail ?? plugin
  ).config_status;
  const missing =
    emailProvider && !configured
      ? missingEmailFields(emailProvider, detail?.global_config)
      : savedMissing;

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
          onClick={() => {
            // The form starts from the saved provider each time it opens.
            setEmailProvider(undefined);
            onToggleExpanded();
          }}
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
                  disabled={toggling || (!plugin.enabled && !configured)}
                />
                <Label
                  htmlFor={`toggle-${plugin.id}`}
                  className="cursor-pointer peer-disabled:cursor-not-allowed"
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

            {/* The runtime error of an unconfigured plugin only repeats
                which fields are missing. */}
            {detail && configured && <PluginFailureNotice plugin={detail} />}

            {missing.length > 0 && (
              <Notice tone="warning">
                <WarningCircle />
                <p>
                  {t(
                    plugin.enabled
                      ? 'card.missingConfigEnabled'
                      : 'card.missingConfig',
                    { fields: configFieldList(plugin.id, missing) },
                  )}
                </p>
              </Notice>
            )}

            <PluginConfiguration
              plugin={plugin}
              detail={detail}
              loading={detailLoading}
              onEmailProviderChange={setEmailProvider}
            />
          </div>
        )}
      </CardContent>
    </Card>
  );
}
