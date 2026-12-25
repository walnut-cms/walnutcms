import {
  FolderSimple,
  GitBranch,
  Plus,
  TagChevron,
} from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { TaxonomyCard } from '@/components/taxonomies/TaxonomyCard';
import { TaxonomyDialog } from '@/components/taxonomies/TaxonomyDialog';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader } from '@/components/ui/card';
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
import { Skeleton } from '@/components/ui/skeleton';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useSiteStore } from '@/hooks/useSites';
import { useDeleteTaxonomy, useTaxonomies } from '@/hooks/useTaxonomies';
import type { TaxonomyDefinition } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

export function Taxonomies() {
  const { t } = useTranslation('taxonomies');
  const siteId = useSiteStore();
  const { data: taxonomies = [], isLoading } = useTaxonomies(siteId);
  const [selectedTaxonomyKey, setSelectedTaxonomyKey] = useState('');
  const [taxonomyDialog, setTaxonomyDialog] = useState<{
    open: boolean;
    taxonomy: TaxonomyDefinition | null;
  }>({ open: false, taxonomy: null });
  const deleteTaxonomy = useDeleteTaxonomy();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();

  const selectedTaxonomy =
    taxonomies.find((taxonomy) => taxonomy.key === selectedTaxonomyKey) ??
    taxonomies[0];

  const createTaxonomy = () =>
    setTaxonomyDialog({ open: true, taxonomy: null });

  const handleDeleteTaxonomy = async (taxonomy: TaxonomyDefinition) => {
    const confirmed = await confirmDelete({
      title: t('taxonomy.deleteTitle', { name: taxonomy.name }),
    });
    if (!confirmed) return;

    try {
      await deleteTaxonomy.mutateAsync({ siteId, taxonomyKey: taxonomy.key });
      toast.success(t('taxonomy.deleted'));
      setSelectedTaxonomyKey('');
    } catch (error) {
      toast.error(errorMessage(error, t('taxonomy.deleteFailed')));
    }
  };

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('page.title')}</PageTitle>
          <PageDescription>{t('page.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button onClick={createTaxonomy}>
            <Plus className="h-4 w-4" />
            {t('taxonomy.new')}
          </Button>
        </PageActions>
      </PageHeader>

      {isLoading ? (
        <Card>
          <CardHeader>
            <Skeleton className="h-9 w-64 max-w-full rounded-md" />
          </CardHeader>
          <CardContent className="space-y-3">
            <Skeleton className="h-12 w-full rounded-md" />
            <Skeleton className="h-12 w-full rounded-md" />
            <Skeleton className="h-12 w-full rounded-md" />
          </CardContent>
        </Card>
      ) : selectedTaxonomy ? (
        <>
          <Tabs
            value={selectedTaxonomy.key}
            onValueChange={setSelectedTaxonomyKey}
          >
            <TabsList aria-label={t('page.title')}>
              {taxonomies.map((taxonomy) => {
                const ModeIcon =
                  taxonomy.mode === 'hierarchical' ? GitBranch : TagChevron;
                return (
                  <TabsTrigger key={taxonomy.id} value={taxonomy.key}>
                    <ModeIcon className="h-3.5 w-3.5 shrink-0" />
                    <span>{taxonomy.name}</span>
                  </TabsTrigger>
                );
              })}
            </TabsList>
          </Tabs>

          <TaxonomyCard
            key={selectedTaxonomy.id}
            siteId={siteId}
            taxonomy={selectedTaxonomy}
            onConfigure={() =>
              setTaxonomyDialog({ open: true, taxonomy: selectedTaxonomy })
            }
            onDelete={() => void handleDeleteTaxonomy(selectedTaxonomy)}
          />
        </>
      ) : (
        <EmptyState>
          <EmptyStateIcon>
            <FolderSimple className="h-4 w-4" />
          </EmptyStateIcon>
          <EmptyStateTitle>{t('page.empty')}</EmptyStateTitle>
          <EmptyStateDescription>{t('page.emptyHint')}</EmptyStateDescription>
          <Button
            variant="outline"
            size="sm"
            className="mt-4"
            onClick={createTaxonomy}
          >
            <Plus className="h-3.5 w-3.5" />
            {t('taxonomy.new')}
          </Button>
        </EmptyState>
      )}

      <TaxonomyDialog
        siteId={siteId}
        open={taxonomyDialog.open}
        taxonomy={taxonomyDialog.taxonomy}
        onOpenChange={(open) =>
          setTaxonomyDialog((current) => ({ ...current, open }))
        }
        onCreated={setSelectedTaxonomyKey}
      />
      {confirmDeleteDialog}
    </Page>
  );
}
