import { Trans, useTranslation } from 'react-i18next';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import type { SiteStorageFields, StorageProvider } from '@/lib/api';

type TextField = {
  key: Exclude<keyof SiteStorageFields, 'storage_provider' | 's3_is_private'>;
  label:
    | 'bucket'
    | 'endpoint'
    | 'publicUrl'
    | 'accessKey'
    | 'secretKey'
    | 'region'
    | 'cloudfrontUrl';
  secret?: boolean;
  optional?: boolean;
  /** An example value, or a catalog key under `sites:storage.placeholders`. */
  placeholder?: string;
  placeholderKey?: 's3Endpoint';
};
const providerFields: Record<StorageProvider, TextField[]> = {
  // Local storage has no per-site settings: the directory is set on the
  // server with LOCAL_STORAGE_DIR.
  local: [],
  r2: [
    { key: 'r2_bucket', label: 'bucket', placeholder: 'my-bucket' },
    {
      key: 'r2_endpoint',
      label: 'endpoint',
      placeholder: 'https://account-id.r2.cloudflarestorage.com',
    },
    {
      key: 'r2_public_url',
      label: 'publicUrl',
      placeholder: 'https://cdn.example.com',
    },
    { key: 'r2_access_key', label: 'accessKey', secret: true },
    { key: 'r2_secret_key', label: 'secretKey', secret: true },
  ],
  s3: [
    { key: 's3_bucket', label: 'bucket', placeholder: 'my-bucket' },
    { key: 's3_region', label: 'region', placeholder: 'us-east-1' },
    {
      key: 's3_endpoint',
      label: 'endpoint',
      optional: true,
      placeholderKey: 's3Endpoint',
    },
    {
      key: 'cloudfront_url',
      label: 'cloudfrontUrl',
      optional: true,
      placeholder: 'https://d123456.cloudfront.net',
    },
    { key: 's3_access_key', label: 'accessKey', secret: true },
    { key: 's3_secret_key', label: 'secretKey', secret: true },
  ],
};

export function StorageProviderFields({
  value,
  onChange,
  editing = false,
}: {
  value: SiteStorageFields;
  onChange: (patch: Partial<SiteStorageFields>) => void;
  editing?: boolean;
}) {
  const { t } = useTranslation('sites');
  const provider = value.storage_provider || 'r2';
  return (
    <>
      <div className="space-y-2">
        <Label htmlFor="storage-provider">{t('storage.provider')}</Label>
        <Select
          value={provider}
          onValueChange={(next: StorageProvider) =>
            onChange({ storage_provider: next })
          }
        >
          <SelectTrigger id="storage-provider">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="r2">Cloudflare R2</SelectItem>
            <SelectItem value="s3">AWS S3</SelectItem>
            <SelectItem value="local">{t('storage.local')}</SelectItem>
          </SelectContent>
        </Select>
      </div>
      {provider === 'local' && (
        <p className="text-sm text-muted-foreground">
          <Trans
            t={t}
            i18nKey="storage.localHint"
            components={{ code: <code className="font-mono text-xs" /> }}
          />
        </p>
      )}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        {providerFields[provider].map((field) => {
          const optional = field.optional || (editing && field.secret);
          return (
            <div key={field.key} className="space-y-2">
              <Label htmlFor={field.key}>
                {t(`storage.fields.${field.label}`)}
                {optional ? ` ${t('storage.optional')}` : editing ? '' : ' *'}
              </Label>
              <Input
                id={field.key}
                type={field.secret ? 'password' : 'text'}
                value={value[field.key] || ''}
                placeholder={
                  editing && field.secret
                    ? t('storage.keepExisting')
                    : field.placeholderKey
                      ? t(`storage.placeholders.${field.placeholderKey}`)
                      : field.placeholder
                }
                onChange={(event) =>
                  onChange({ [field.key]: event.target.value })
                }
              />
            </div>
          );
        })}
        {provider === 's3' && (
          <div className="flex items-center space-x-2 sm:col-span-2">
            <Checkbox
              id="s3_is_private"
              checked={value.s3_is_private || false}
              onCheckedChange={(checked) =>
                onChange({ s3_is_private: checked === true })
              }
            />
            <Label htmlFor="s3_is_private">{t('storage.privateBucket')}</Label>
          </div>
        )}
      </div>
    </>
  );
}

/**
 * The storage part of a site update: the chosen provider and its own
 * settings, trimmed. Blank secrets are left out so the stored ones are kept.
 */
export function storageUpdatePayload(
  fields: SiteStorageFields,
): SiteStorageFields {
  const payload: SiteStorageFields = {
    storage_provider: fields.storage_provider,
  };
  if (fields.storage_provider === 'r2') {
    payload.r2_bucket = fields.r2_bucket?.trim();
    payload.r2_endpoint = fields.r2_endpoint?.trim();
    payload.r2_public_url = fields.r2_public_url?.trim();
    if (fields.r2_access_key) payload.r2_access_key = fields.r2_access_key;
    if (fields.r2_secret_key) payload.r2_secret_key = fields.r2_secret_key;
  } else if (fields.storage_provider === 's3') {
    payload.s3_bucket = fields.s3_bucket?.trim();
    payload.s3_region = fields.s3_region?.trim();
    payload.s3_endpoint = fields.s3_endpoint?.trim();
    payload.s3_is_private = fields.s3_is_private;
    payload.cloudfront_url = fields.cloudfront_url?.trim();
    if (fields.s3_access_key) payload.s3_access_key = fields.s3_access_key;
    if (fields.s3_secret_key) payload.s3_secret_key = fields.s3_secret_key;
  }
  return payload;
}
