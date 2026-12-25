import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import {
  describedBy,
  NumberField,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from './SettingsCard';
import { rangeError, useSettingsForm } from './settingsForm';

const INSTANCE_KEYS = ['site_name'] as const;
const INSTANCE_DEFAULTS = { site_name: 'WalnutCMS' };
const MAX_SITE_NAME_LENGTH = 80;

export function GeneralSettingsSection() {
  const { t } = useTranslation('settings');
  const form = useSettingsForm(INSTANCE_KEYS, INSTANCE_DEFAULTS);
  const name = form.values.site_name;
  const nameError =
    name.trim() === ''
      ? t('general.nameRequired')
      : name.length > MAX_SITE_NAME_LENGTH
        ? t('general.nameTooLong', { count: MAX_SITE_NAME_LENGTH })
        : undefined;

  return (
    <SettingsCard
      title={t('general.title')}
      description={t('general.description')}
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          invalid={Boolean(nameError)}
          saving={form.isSaving}
          onSave={form.save}
          onReset={form.reset}
        />
      }
    >
      <SettingRow
        controlId="site_name"
        label={t('general.name')}
        description={t('general.nameHint')}
        error={form.dirty ? nameError : undefined}
      >
        <Input
          id="site_name"
          className="sm:w-72"
          value={name}
          maxLength={MAX_SITE_NAME_LENGTH}
          onChange={(event) => form.set('site_name', event.target.value)}
          placeholder="WalnutCMS"
          disabled={form.isLoading}
          aria-invalid={form.dirty && nameError ? true : undefined}
          aria-describedby={describedBy('site_name', nameError)}
        />
      </SettingRow>
    </SettingsCard>
  );
}

const UPLOAD_KEYS = ['max_upload_size_mb'] as const;
const UPLOAD_DEFAULTS = { max_upload_size_mb: 50 };
const MIN_UPLOAD_MB = 1;
const MAX_UPLOAD_MB = 10240;

export function UploadSettingsSection() {
  const { t } = useTranslation('settings');
  const form = useSettingsForm(UPLOAD_KEYS, UPLOAD_DEFAULTS);
  const sizeError = rangeError(
    form.values.max_upload_size_mb,
    MIN_UPLOAD_MB,
    MAX_UPLOAD_MB,
  );

  return (
    <SettingsCard
      title={t('uploads.title')}
      description={t('uploads.description')}
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          invalid={Boolean(sizeError)}
          saving={form.isSaving}
          onSave={form.save}
          onReset={form.reset}
        />
      }
    >
      <SettingRow
        controlId="max_upload_size_mb"
        label={t('uploads.maxSize')}
        description={t('uploads.maxSizeHint')}
        error={sizeError}
      >
        <NumberField
          id="max_upload_size_mb"
          unit="MB"
          min={MIN_UPLOAD_MB}
          max={MAX_UPLOAD_MB}
          value={form.values.max_upload_size_mb}
          onChange={(value) => form.set('max_upload_size_mb', value)}
          error={sizeError}
        />
      </SettingRow>
    </SettingsCard>
  );
}
