import { useTranslation } from 'react-i18next';
import { AgentConnections } from '@/components/account/AgentConnections';
import { CopyField } from '@/components/ui/copy-field';
import { useAuth } from '@/contexts/AuthContext';
import { hasPermission } from '@/lib/api';
import {
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
  SwitchRow,
} from './SettingsCard';
import { useSettingsForm } from './settingsForm';

const AGENT_KEYS = ['agent_access_enabled'] as const;
const AGENT_DEFAULTS = { agent_access_enabled: false };

/** The MCP endpoint AI apps connect to. It is served on the admin origin. */
export function mcpServerURL() {
  return `${window.location.origin}/mcp`;
}

export function AIAppsSettingsSection() {
  const { t } = useTranslation('settings');
  const { user } = useAuth();
  const form = useSettingsForm(AGENT_KEYS, AGENT_DEFAULTS);
  const enabled = form.values.agent_access_enabled;
  const canManageUsers = hasPermission(user, 'users:manage');

  return (
    <>
      <SettingsCard
        title={t('aiApps.title')}
        description={t('aiApps.description')}
        footer={
          <SettingsSaveFooter
            dirty={form.dirty}
            saving={form.isSaving}
            onSave={form.save}
            onReset={form.reset}
            note="Turning this off stops every connected app at once. Connections come back if you turn it on again before they end."
          />
        }
      >
        <SwitchRow
          id="agent_access_enabled"
          label={t('aiApps.allow')}
          description={t('aiApps.allowHint')}
          checked={enabled}
          onChange={(value) => form.set('agent_access_enabled', value)}
          disabled={form.isLoading}
        />
        <SettingRow
          label={t('aiApps.serverUrl')}
          description={
            enabled ? t('aiApps.serverUrlHint') : t('aiApps.serverUrlDisabled')
          }
          stacked
        >
          <CopyField value={mcpServerURL()} label={t('aiApps.copyUrl')} />
        </SettingRow>
      </SettingsCard>

      {canManageUsers && (
        <SettingsCard
          title={t('aiApps.connected')}
          description={t('aiApps.connectedHint')}
        >
          <AgentConnections
            scope="all"
            emptyText="No apps are connected."
            framed={false}
          />
        </SettingsCard>
      )}
    </>
  );
}
