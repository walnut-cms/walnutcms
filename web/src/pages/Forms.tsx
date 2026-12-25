import { FileText, Plus } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { FormActionsMenu } from '@/components/forms/FormActionsMenu';
import { Button } from '@/components/ui/button';
import { DataTableFrame } from '@/components/ui/data-table-frame';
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
import { useFormActions } from '@/hooks/useFormActions';
import { useForms } from '@/hooks/useForms';
import { useSiteStore } from '@/hooks/useSites';
import { formatCount, formatDateTime, formatRelativeTime } from '@/lib/format';

export function Forms() {
  const { t } = useTranslation('forms');
  const siteId = useSiteStore();
  const navigate = useNavigate();
  const { data: forms = [], isLoading, isError } = useForms(siteId);
  const formActions = useFormActions(siteId);

  if (!siteId) {
    return (
      <div className="py-12 text-center text-muted-foreground">
        {t('list.selectSite')}
      </div>
    );
  }

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('list.title')}</PageTitle>
          <PageDescription>{t('list.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button asChild>
            <Link to="/forms/new">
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
      ) : forms.length === 0 ? (
        <EmptyState>
          <EmptyStateIcon>
            <FileText />
          </EmptyStateIcon>
          <EmptyStateTitle>{t('list.empty')}</EmptyStateTitle>
          <EmptyStateDescription>{t('list.emptyHint')}</EmptyStateDescription>
        </EmptyState>
      ) : (
        <DataTableFrame>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('list.columns.form')}</TableHead>
                <TableHead>{t('list.columns.status')}</TableHead>
                <TableHead className="text-right">
                  {t('list.columns.responses')}
                </TableHead>
                <TableHead className="text-right">
                  {t('list.columns.unread')}
                </TableHead>
                <TableHead>{t('list.columns.endpoint')}</TableHead>
                <TableHead>{t('list.columns.updated')}</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">{t('list.columns.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {forms.map((form) => (
                <TableRow
                  key={form.id}
                  className="cursor-pointer"
                  onClick={() => navigate(`/forms/${form.id}`)}
                >
                  <TableCell>
                    <Link
                      to={`/forms/${form.id}`}
                      className="rounded-sm font-medium outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/35"
                      onClick={(event) => event.stopPropagation()}
                    >
                      {form.name}
                    </Link>
                    {form.description && (
                      <div className="max-w-sm truncate text-xs text-muted-foreground">
                        {form.description}
                      </div>
                    )}
                  </TableCell>
                  <TableCell>
                    <StatusBadge tone={form.is_active ? 'success' : 'neutral'}>
                      {form.is_active ? t('list.active') : t('list.inactive')}
                    </StatusBadge>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {formatCount(form.response_count ?? 0)}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {form.unread_count ? (
                      <span className="inline-flex items-center gap-1.5 font-medium">
                        <span
                          aria-hidden
                          className="size-1.5 rounded-full bg-violet"
                        />
                        {formatCount(form.unread_count)}
                      </span>
                    ) : (
                      <span className="text-muted-foreground">
                        {formatCount(0)}
                      </span>
                    )}
                  </TableCell>
                  <TableCell>
                    <code className="rounded-sm bg-muted px-1 text-xs">
                      /form/{form.slug}
                    </code>
                  </TableCell>
                  <TableCell
                    className="whitespace-nowrap text-muted-foreground"
                    title={formatDateTime(form.updated_at)}
                  >
                    {formatRelativeTime(form.updated_at)}
                  </TableCell>
                  <TableCell onClick={(event) => event.stopPropagation()}>
                    <FormActionsMenu form={form} actions={formActions}>
                      <RowMenuButton
                        label={t('list.actionsFor', { name: form.name })}
                      />
                    </FormActionsMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </DataTableFrame>
      )}
      {formActions.dialog}
    </Page>
  );
}
