import { useTranslation } from 'react-i18next';
import { i18n } from '@/i18n';
import { formatCount } from '@/lib/format';
import {
  NumberField,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from './SettingsCard';
import { rangeError, useSettingsForm } from './settingsForm';

const RETENTION_KEYS = [
  'audit_log_retention_days',
  'api_usage_retention_days',
  'email_outbox_retention_days',
] as const;
const RETENTION_DEFAULTS = {
  audit_log_retention_days: 365,
  api_usage_retention_days: 90,
  email_outbox_retention_days: 7,
};

// These limits mirror the server's validation.
const AUDIT_LOG_MIN = 30;
const AUDIT_LOG_MAX = 3650;
const API_USAGE_MIN = 90;
const API_USAGE_MAX = 730;
const EMAIL_OUTBOX_MIN = 1;
const EMAIL_OUTBOX_MAX = 90;

function auditLogError(days: number) {
  if (days === 0) return undefined;
  const error = rangeError(days, AUDIT_LOG_MIN, AUDIT_LOG_MAX);
  return error
    ? i18n.t('settings:retention.auditLogRange', {
        min: formatCount(AUDIT_LOG_MIN),
        max: formatCount(AUDIT_LOG_MAX),
      })
    : undefined;
}

export function RetentionSettingsSection() {
  const { t } = useTranslation(['settings', 'common']);
  const form = useSettingsForm(RETENTION_KEYS, RETENTION_DEFAULTS);
  const errors = {
    audit_log_retention_days: auditLogError(
      form.values.audit_log_retention_days,
    ),
    api_usage_retention_days: rangeError(
      form.values.api_usage_retention_days,
      API_USAGE_MIN,
      API_USAGE_MAX,
    ),
    email_outbox_retention_days: rangeError(
      form.values.email_outbox_retention_days,
      EMAIL_OUTBOX_MIN,
      EMAIL_OUTBOX_MAX,
    ),
  };

  return (
    <SettingsCard
      title={t('retention.title')}
      description={t('retention.description')}
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          invalid={Object.values(errors).some(Boolean)}
          saving={form.isSaving}
          onSave={form.save}
          onReset={form.reset}
          note="Cleanup runs every hour."
        />
      }
    >
      <SettingRow
        controlId="audit_log_retention_days"
        label={t('retention.auditLog')}
        description={t('retention.auditLogHint')}
        error={errors.audit_log_retention_days}
      >
        <NumberField
          id="audit_log_retention_days"
          unit={t('common:units.days')}
          min={0}
          max={AUDIT_LOG_MAX}
          value={form.values.audit_log_retention_days}
          onChange={(value) => form.set('audit_log_retention_days', value)}
          error={errors.audit_log_retention_days}
        />
      </SettingRow>
      <SettingRow
        controlId="api_usage_retention_days"
        label={t('retention.apiUsage')}
        description={t('retention.apiUsageHint')}
        error={errors.api_usage_retention_days}
      >
        <NumberField
          id="api_usage_retention_days"
          unit={t('common:units.days')}
          min={API_USAGE_MIN}
          max={API_USAGE_MAX}
          value={form.values.api_usage_retention_days}
          onChange={(value) => form.set('api_usage_retention_days', value)}
          error={errors.api_usage_retention_days}
        />
      </SettingRow>
      <SettingRow
        controlId="email_outbox_retention_days"
        label={t('retention.emailLog')}
        description={t('retention.emailLogHint')}
        error={errors.email_outbox_retention_days}
      >
        <NumberField
          id="email_outbox_retention_days"
          unit={t('common:units.days')}
          min={EMAIL_OUTBOX_MIN}
          max={EMAIL_OUTBOX_MAX}
          value={form.values.email_outbox_retention_days}
          onChange={(value) => form.set('email_outbox_retention_days', value)}
          error={errors.email_outbox_retention_days}
        />
      </SettingRow>
      <SettingRow
        label={t('retention.spam')}
        description={t('retention.spamHint')}
      />
    </SettingsCard>
  );
}
