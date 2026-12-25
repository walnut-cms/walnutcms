import {
  ArrowSquareOut,
  Cloud,
  Globe,
  HardDrives,
  Key,
  Plus,
  Power,
  SlidersHorizontal,
  Trash,
} from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { Button } from '@/components/ui/button';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { RowMenuButton } from '@/components/ui/row-action';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useSiteActions } from '@/hooks/useSiteActions';
import { useSites } from '@/hooks/useSites';
import type { SiteSummary } from '@/lib/api';
import { formatDate } from '@/lib/format';

const STORAGE_DISPLAY = {
  local: { icon: HardDrives, key: 'local' },
  s3: { icon: Cloud, key: 's3' },
  r2: { icon: Cloud, key: 'r2' },
} as const;

function getStorageDisplay(site: SiteSummary) {
  return STORAGE_DISPLAY[site.storage_provider] ?? STORAGE_DISPLAY.r2;
}

export function Sites() {
  const { t } = useTranslation(['sites', 'common']);
  const navigate = useNavigate();
  const { data: sites = [], isLoading, isError } = useSites();
  const siteActions = useSiteActions();

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('list.title')}</PageTitle>
          <PageDescription>{t('list.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button asChild>
            <Link to="/sites/new">
              <Plus className="h-4 w-4" />
              {t('list.new')}
            </Link>
          </Button>
        </PageActions>
      </PageHeader>

      {isLoading ? (
        <div className="space-y-2">
          {Array.from({ length: 3 }).map((_, index) => (
            <Skeleton key={index} className="h-14 w-full rounded-lg" />
          ))}
        </div>
      ) : isError ? (
        <EmptyState>
          <EmptyStateDescription className="mt-0 text-destructive">
            {t('list.loadFailed')}
          </EmptyStateDescription>
        </EmptyState>
      ) : sites.length === 0 ? (
        <EmptyState>
          <EmptyStateIcon>
            <Globe />
          </EmptyStateIcon>
          <EmptyStateTitle>{t('list.empty')}</EmptyStateTitle>
          <EmptyStateDescription>{t('list.emptyHint')}</EmptyStateDescription>
        </EmptyState>
      ) : (
        <DataTableFrame>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('list.columns.site')}</TableHead>
                <TableHead>{t('list.columns.domain')}</TableHead>
                <TableHead>{t('list.columns.storage')}</TableHead>
                <TableHead>{t('list.columns.status')}</TableHead>
                <TableHead>{t('list.columns.created')}</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">{t('list.columns.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sites.map((site) => {
                const storage = getStorageDisplay(site);
                const StorageIcon = storage.icon;
                const sitePath = `/sites/${site.id}`;
                return (
                  <TableRow
                    key={site.id}
                    className="cursor-pointer"
                    onClick={() => navigate(sitePath)}
                  >
                    <TableCell>
                      <Link
                        to={sitePath}
                        className="rounded-sm font-medium outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/35"
                        onClick={(event) => event.stopPropagation()}
                      >
                        {site.name}
                      </Link>
                      <div className="font-mono text-xs text-muted-foreground">
                        {site.id}
                      </div>
                    </TableCell>
                    <TableCell>
                      {site.domain ? (
                        <a
                          href={`https://${site.domain}`}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex items-center gap-1 rounded-sm text-muted-foreground outline-none hover:text-foreground hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/35"
                          onClick={(event) => event.stopPropagation()}
                        >
                          {site.domain}
                          <ArrowSquareOut
                            className="size-3.5"
                            aria-hidden="true"
                          />
                          <span className="sr-only">
                            {t('common:opensInNewTab')}
                          </span>
                        </a>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2">
                        <StorageIcon className="size-4 text-muted-foreground" />
                        <span className="text-sm">
                          {t(`list.storage.${storage.key}`)}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <StatusBadge
                        tone={site.is_active ? 'success' : 'neutral'}
                      >
                        {site.is_active ? t('list.active') : t('page.inactive')}
                      </StatusBadge>
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      {formatDate(site.created_at)}
                    </TableCell>
                    <TableCell onClick={(event) => event.stopPropagation()}>
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <RowMenuButton
                            label={t('list.actionsFor', { name: site.name })}
                          />
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem asChild>
                            <Link to={sitePath}>
                              <SlidersHorizontal />
                              {t('list.settings')}
                            </Link>
                          </DropdownMenuItem>
                          <DropdownMenuItem asChild>
                            <Link to={`${sitePath}/api-keys`}>
                              <Key />
                              {t('list.apiKeys')}
                            </Link>
                          </DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem
                            onClick={() => void siteActions.toggleActive(site)}
                          >
                            <Power />
                            {site.is_active
                              ? t('lifecycle.deactivate')
                              : t('lifecycle.activate')}
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            variant="destructive"
                            onClick={() => siteActions.remove(site)}
                          >
                            <Trash />
                            {t('common:actions.delete')}
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </DataTableFrame>
      )}
      {siteActions.dialog}
    </Page>
  );
}
