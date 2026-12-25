import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { useInstallSidecar } from '@/hooks/usePlugins';
import { useSites } from '@/hooks/useSites';
import type { PluginDetail } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

/** Uploads a sidecar package. The plugin is installed disabled; when it
 * needs approval, `onInstalled` lets the page open the permission review. */
export function InstallSidecarDialog({
  open,
  onOpenChange,
  onInstalled,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onInstalled: (plugin: PluginDetail) => void;
}) {
  const { t } = useTranslation(['plugins', 'common']);
  const { data: sites = [] } = useSites();
  const installSidecar = useInstallSidecar();
  const [packageFile, setPackageFile] = useState<File | null>(null);
  const [siteId, setSiteId] = useState('');

  const install = () => {
    if (!packageFile) return;
    installSidecar.mutate(
      { file: packageFile, siteId },
      {
        onSuccess: (plugin) => {
          onOpenChange(false);
          setSiteId('');
          setPackageFile(null);
          toast.success(t('sidecar.installed', { name: plugin.name }));
          onInstalled(plugin);
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('sidecar.installTitle')}</DialogTitle>
          <DialogDescription>
            {t('sidecar.installDescription')}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <div className="grid gap-1.5">
            <Label htmlFor="sidecar-package" className="text-xs">
              {t('sidecar.package')}
            </Label>
            <Input
              id="sidecar-package"
              type="file"
              accept=".zip,.cms-plugin"
              onChange={(event) =>
                setPackageFile(event.target.files?.[0] ?? null)
              }
            />
          </div>
          <div className="grid gap-1.5">
            <Label className="text-xs">{t('sidecar.site')}</Label>
            <Select value={siteId} onValueChange={setSiteId}>
              <SelectTrigger>
                <SelectValue placeholder={t('sidecar.selectSite')} />
              </SelectTrigger>
              <SelectContent>
                {sites.map((site) => (
                  <SelectItem key={site.id} value={site.id}>
                    {site.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common:actions.cancel')}
          </Button>
          <Button
            onClick={install}
            disabled={installSidecar.isPending || !packageFile || !siteId}
          >
            {t('sidecar.install')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
