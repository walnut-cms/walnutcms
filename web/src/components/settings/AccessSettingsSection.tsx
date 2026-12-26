import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { Button } from '@/components/ui/button';
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { useAuth } from '@/contexts/AuthContext';
import { EMAIL_PLUGIN_ID, usePluginDetail } from '@/hooks/usePlugins';
import type { PluginDetail } from '@/lib/api';
import { USER_ROLES } from '@/lib/constants';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
  SwitchRow,
} from './SettingsCard';
import { useHasDrafts, useSettingsForm } from './settingsForm';

const VERIFICATION_KEY = 'require_email_verification';

const REGISTRATION_KEYS = [
  'registration_enabled',
  VERIFICATION_KEY,
  'require_admin_approval',
  'default_user_role',
] as const;
const REGISTRATION_DEFAULTS = {
  registration_enabled: true,
  require_email_verification: false,
  require_admin_approval: true,
  default_user_role: 'author',
};

function emailDeliveryStatus(plugin: PluginDetail) {
  if (!plugin.enabled) {
    return { label: 'emailDisabled', tone: 'neutral' } as const;
  }
  if (!plugin.config_status.is_configured) {
    return { label: 'emailNotConfigured', tone: 'danger' } as const;
  }
  return plugin.runtime_state === 'running'
    ? ({ label: 'emailReady', tone: 'success' } as const)
    : ({ label: 'emailNeedsAttention', tone: 'danger' } as const);
}

const SITE_ACCESS_KEYS = ['restrict_users_to_single_site'] as const;
const SITE_ACCESS_DEFAULTS = { restrict_users_to_single_site: false };

// The server only accepts roles below admin as the sign-up default.
const assignableRoles = Object.entries(USER_ROLES).filter(
  ([key]) => key !== 'super_admin' && key !== 'admin',
);

export function AccessSettingsSection() {
  const { t } = useTranslation('settings');
  const { user } = useAuth();
  const isSuperAdmin = user?.role === 'super_admin';
  const registration = useSettingsForm(
    REGISTRATION_KEYS,
    REGISTRATION_DEFAULTS,
  );
  const siteAccess = useSettingsForm(SITE_ACCESS_KEYS, SITE_ACCESS_DEFAULTS);
  const { data: emailPlugin } = usePluginDetail(EMAIL_PLUGIN_ID);
  const emailStatus = emailPlugin && emailDeliveryStatus(emailPlugin);
  // Only super admins can read the plugin; the server checks for everyone.
  const emailUnavailable =
    emailStatus !== undefined && emailStatus.label !== 'emailReady';
  const requireVerification = registration.values.require_email_verification;
  const verificationEdited = useHasDrafts([VERIFICATION_KEY]);
  // Undoing an unsaved edit stays possible.
  const verificationLocked =
    emailUnavailable && !requireVerification && !verificationEdited;

  return (
    <>
      <SettingsCard
        title={t('access.registration')}
        description={t('access.registrationHint')}
        footer={
          <SettingsSaveFooter
            dirty={registration.dirty}
            saving={registration.isSaving}
            onSave={registration.save}
            onReset={registration.reset}
          />
        }
      >
        <SwitchRow
          id="registration_enabled"
          label={t('access.allowSignups')}
          description={t('access.allowSignupsHint')}
          checked={registration.values.registration_enabled}
          onChange={(value) => registration.set('registration_enabled', value)}
          disabled={registration.isLoading}
        />
        <SwitchRow
          id="require_email_verification"
          label={t('access.requireVerification')}
          description={t(
            verificationLocked
              ? 'access.requireVerificationLockedHint'
              : 'access.requireVerificationHint',
          )}
          checked={requireVerification}
          onChange={(value) => registration.set(VERIFICATION_KEY, value)}
          disabled={registration.isLoading || verificationLocked}
        />
        <SwitchRow
          id="require_admin_approval"
          label={t('access.requireApproval')}
          description={t('access.requireApprovalHint')}
          checked={registration.values.require_admin_approval}
          onChange={(value) =>
            registration.set('require_admin_approval', value)
          }
          disabled={registration.isLoading}
        />
        <SettingRow
          controlId="default_user_role"
          label={t('access.defaultRole')}
          description={t('access.defaultRoleHint')}
        >
          <Select
            value={registration.values.default_user_role}
            onValueChange={(value) =>
              registration.set('default_user_role', value)
            }
            disabled={registration.isLoading}
          >
            <SelectTrigger
              id="default_user_role"
              className="w-full sm:w-44"
              aria-describedby={describedBy('default_user_role')}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {assignableRoles.map(([key, value]) => (
                <SelectItem key={key} value={key}>
                  {value.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingRow>
        {emailUnavailable && requireVerification && (
          <div className="px-5 py-4 sm:px-6">
            <Notice tone="warning">{t('access.verificationNeedsEmail')}</Notice>
          </div>
        )}
      </SettingsCard>

      <SettingsCard
        title={t('access.emailDelivery')}
        description={t('access.emailDeliveryHint')}
        action={
          emailStatus && (
            <StatusBadge tone={emailStatus.tone}>
              {t(`access.${emailStatus.label}`)}
            </StatusBadge>
          )
        }
      >
        {isSuperAdmin ? (
          <SettingRow
            label={t('access.emailPlugin')}
            description={t('access.emailPluginHint')}
          >
            <Button variant="outline" size="sm" asChild>
              <Link to="/plugins">{t('access.openPlugins')}</Link>
            </Button>
          </SettingRow>
        ) : (
          <SettingRow
            label={t('access.managedBySuperAdmin')}
            description={t('access.managedBySuperAdminHint')}
          />
        )}
      </SettingsCard>

      <SettingsCard
        title={t('access.siteAccess')}
        description={t('access.siteAccessHint')}
        footer={
          <SettingsSaveFooter
            dirty={siteAccess.dirty}
            saving={siteAccess.isSaving}
            onSave={siteAccess.save}
            onReset={siteAccess.reset}
          />
        }
      >
        <SwitchRow
          id="restrict_users_to_single_site"
          label={t('access.singleSite')}
          description={t('access.singleSiteHint')}
          checked={siteAccess.values.restrict_users_to_single_site}
          onChange={(value) =>
            siteAccess.set('restrict_users_to_single_site', value)
          }
          disabled={siteAccess.isLoading}
        />
      </SettingsCard>
    </>
  );
}
