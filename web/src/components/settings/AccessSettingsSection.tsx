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
import { usePluginDetail } from '@/hooks/usePlugins';
import { USER_ROLES } from '@/lib/constants';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
  SwitchRow,
} from './SettingsCard';
import { useSettingsForm } from './settingsForm';

const EMAIL_PLUGIN_ID = 'email.aws_ses';

const REGISTRATION_KEYS = [
  'registration_enabled',
  'require_email_verification',
  'require_admin_approval',
  'default_user_role',
] as const;
const REGISTRATION_DEFAULTS = {
  registration_enabled: true,
  require_email_verification: true,
  require_admin_approval: true,
  default_user_role: 'author',
};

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
  const emailReady = Boolean(
    emailPlugin?.enabled && emailPlugin.config_status.is_configured,
  );
  const verificationNeedsEmail =
    registration.values.require_email_verification &&
    isSuperAdmin &&
    emailPlugin !== undefined &&
    !emailReady;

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
          description={t('access.requireVerificationHint')}
          checked={registration.values.require_email_verification}
          onChange={(value) =>
            registration.set('require_email_verification', value)
          }
          disabled={registration.isLoading}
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
        {verificationNeedsEmail && (
          <div className="px-5 py-4 sm:px-6">
            <Notice tone="warning">{t('access.verificationNeedsEmail')}</Notice>
          </div>
        )}
      </SettingsCard>

      <SettingsCard
        title={t('access.emailDelivery')}
        description={t('access.emailDeliveryHint')}
        action={
          isSuperAdmin && emailPlugin ? (
            <StatusBadge tone={emailReady ? 'success' : 'neutral'}>
              {emailReady
                ? t('access.emailReady')
                : emailPlugin.enabled
                  ? t('access.emailNotConfigured')
                  : t('access.emailDisabled')}
            </StatusBadge>
          ) : undefined
        }
      >
        {isSuperAdmin ? (
          <SettingRow
            label={t('access.sesPlugin')}
            description={t('access.sesPluginHint')}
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
