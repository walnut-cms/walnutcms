import { useTranslation } from 'react-i18next';
import { useUsage } from '@/hooks/useUsage';
import { UsageList } from './UsageList';

export function AssetUsage({
  siteId,
  assetId,
}: {
  siteId: string;
  assetId: string;
}) {
  const { t } = useTranslation();
  const { data: usage, isError } = useUsage(siteId, 'assets', assetId);
  return (
    <section className="space-y-2">
      <h3 className="text-sm font-medium">{t('usage.title')}</h3>
      {usage && usage.entries.length > 0 ? (
        <UsageList usage={usage} linked />
      ) : (
        <p className="text-sm text-muted-foreground">
          {isError
            ? t('usage.unknown')
            : !usage
              ? t('loading')
              : usage.total > 0
                ? t('usage.usedIn', { count: usage.total })
                : t('usage.none')}
        </p>
      )}
    </section>
  );
}
