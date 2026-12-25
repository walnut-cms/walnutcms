import { Trans, useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { useAuth } from '@/contexts/AuthContext';
import { i18n } from '@/i18n';
import type { TwoFactorRequirement } from '@/lib/api';
import {
  describedBy,
  NumberField,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from './SettingsCard';
import { rangeError, useSettingsForm } from './settingsForm';

const SESSION_KEYS = ['session_lifetime_days'] as const;
const SESSION_DEFAULTS = { session_lifetime_days: 30 };
// These limits mirror the server's validation.
const SESSION_MIN_DAYS = 1;
const SESSION_MAX_DAYS = 90;

const TWO_FACTOR_KEYS = ['two_factor_requirement'] as const;
const TWO_FACTOR_DEFAULTS = {
  two_factor_requirement: 'off' as TwoFactorRequirement,
};

const requirementOptions: { value: TwoFactorRequirement; label: string }[] = [
  {
    value: 'off',
    get label() {
      return i18n.t('settings:security.requirement.off');
    },
  },
  {
    value: 'admins',
    get label() {
      return i18n.t('settings:security.requirement.admins');
    },
  },
  {
    value: 'everyone',
    get label() {
      return i18n.t('settings:security.requirement.everyone');
    },
  },
];

/** Mirrors the server: which global roles a requirement covers. */
function requirementCoversRole(
  requirement: TwoFactorRequirement,
  role: string | undefined,
) {
  if (requirement === 'everyone') return true;
  if (requirement === 'admins') {
    return role === 'super_admin' || role === 'admin';
  }
  return false;
}

export function SecuritySettingsSection() {
  const { t } = useTranslation(['settings', 'common']);
  const { user } = useAuth();
  const sessions = useSettingsForm(SESSION_KEYS, SESSION_DEFAULTS);
  const twoFactor = useSettingsForm(TWO_FACTOR_KEYS, TWO_FACTOR_DEFAULTS);
  const lifetimeError = rangeError(
    sessions.values.session_lifetime_days,
    SESSION_MIN_DAYS,
    SESSION_MAX_DAYS,
  );
  const requirement = twoFactor.values.two_factor_requirement;
  const coversMeWithoutTwoFactor =
    requirementCoversRole(requirement, user?.role) && !user?.two_factor_enabled;

  return (
    <>
      <SettingsCard
        title={t('security.sessions')}
        description={t('security.sessionsHint')}
        footer={
          <SettingsSaveFooter
            dirty={sessions.dirty}
            invalid={Boolean(lifetimeError)}
            saving={sessions.isSaving}
            onSave={sessions.save}
            onReset={sessions.reset}
            note="Applies to new sign-ins. Devices already signed in keep their current expiry."
          />
        }
      >
        <SettingRow
          controlId="session_lifetime_days"
          label={t('security.lifetime')}
          description={t('security.lifetimeHint')}
          error={lifetimeError}
        >
          <NumberField
            id="session_lifetime_days"
            unit={t('common:units.days')}
            min={SESSION_MIN_DAYS}
            max={SESSION_MAX_DAYS}
            value={sessions.values.session_lifetime_days}
            onChange={(value) => sessions.set('session_lifetime_days', value)}
            error={lifetimeError}
          />
        </SettingRow>
      </SettingsCard>

      <SettingsCard
        title={t('security.twoFactor')}
        description={t('security.twoFactorHint')}
        footer={
          <SettingsSaveFooter
            dirty={twoFactor.dirty}
            saving={twoFactor.isSaving}
            onSave={twoFactor.save}
            onReset={twoFactor.reset}
            note={
              <Trans
                t={t}
                i18nKey="security.manageOwn"
                components={{
                  anchor: (
                    <Link
                      to="/account/security"
                      className="font-medium text-foreground underline underline-offset-4"
                    />
                  ),
                }}
              />
            }
          />
        }
      >
        <SettingRow
          controlId="two_factor_requirement"
          label={t('security.requiredFor')}
          description={t('security.requiredForHint')}
        >
          <Select
            value={requirement}
            onValueChange={(value) =>
              twoFactor.set(
                'two_factor_requirement',
                value as TwoFactorRequirement,
              )
            }
            disabled={twoFactor.isLoading}
          >
            <SelectTrigger
              id="two_factor_requirement"
              className="w-full sm:w-56"
              aria-describedby={describedBy('two_factor_requirement')}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {requirementOptions.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingRow>
        {coversMeWithoutTwoFactor && (
          <div className="px-5 py-4 sm:px-6">
            <Notice tone="warning">{t('security.includesYou')}</Notice>
          </div>
        )}
      </SettingsCard>
    </>
  );
}
