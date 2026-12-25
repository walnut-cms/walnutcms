import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { SettingRow, SettingsCard } from '@/components/settings/SettingsCard';
import { Button } from '@/components/ui/button';
import { useSiteActions } from '@/hooks/useSiteActions';
import type { Site } from '@/lib/api';

export function SiteDangerSection({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const navigate = useNavigate();
  const actions = useSiteActions();

  return (
    <SettingsCard
      title={t('lifecycle.title')}
      description={t('lifecycle.description')}
    >
      <SettingRow
        label={
          site.is_active
            ? t('lifecycle.deactivateSite')
            : t('lifecycle.activateSite')
        }
        description={
          site.is_active
            ? t('lifecycle.deactivateHint')
            : t('lifecycle.activateHint')
        }
      >
        <Button
          variant="outline"
          onClick={() => void actions.toggleActive(site)}
          disabled={actions.isUpdating}
        >
          {site.is_active ? t('lifecycle.deactivate') : t('lifecycle.activate')}
        </Button>
      </SettingRow>
      <SettingRow
        label={t('lifecycle.delete')}
        description={t('lifecycle.deleteHint')}
      >
        <Button
          variant="destructive"
          onClick={() => actions.remove(site, () => navigate('/sites'))}
        >
          {t('lifecycle.delete')}
        </Button>
      </SettingRow>
      {actions.dialog}
    </SettingsCard>
  );
}
