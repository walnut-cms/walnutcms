import {
  CaretDown,
  FileText as FileClock,
  ClockCounterClockwise as History,
  ArrowCounterClockwise as RotateCcw,
} from '@phosphor-icons/react';
import { memo, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { EditorPanelSection } from '@/components/editor/EditorPanelSection';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useContentVersions, useVersionComparison } from '@/hooks/useContent';
import { type ContentSchema } from '@/lib/api';
import { formatDateTime } from '@/lib/format';
import { cn } from '@/lib/utils';
import { taxonomyTermNames, VersionFieldDiff } from './VersionFieldDiff';

// Memoized: the editor page re-renders on every keystroke, and none of these
// props change while typing.
export const ContentVersionHistory = memo(function ContentVersionHistory({
  siteId,
  typeKey,
  entryId,
  schema,
  onRestore: handleRestoreVersion,
}: {
  siteId: string;
  typeKey: string;
  entryId: string;
  schema: ContentSchema;
  /** Leave undefined while versions cannot be restored. */
  onRestore?: (versionId: string) => void;
}) {
  const { t } = useTranslation('content');
  const isEditing = Boolean(entryId);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [versionTab, setVersionTab] = useState('history');
  const versionQuery = useContentVersions(siteId, typeKey, entryId, {
    enabled: isEditing && historyOpen,
  });
  const versions = useMemo(
    () => versionQuery.data?.pages.flatMap((page) => page.items) ?? [],
    [versionQuery.data],
  );
  const [compareBaseChoice, setCompareBaseVersionId] = useState('');
  const [compareTargetChoice, setCompareTargetVersionId] = useState('');
  const [compareDialogOpen, setCompareDialogOpen] = useState(false);
  // Until a version is chosen, the compare selects default to the two most
  // recent versions so the tab shows a diff instead of two empty dropdowns.
  const hasDefaultPair = versions.length >= 2;
  const compareBaseVersionId =
    compareBaseChoice || (hasDefaultPair ? versions[1].id : '');
  const compareTargetVersionId =
    compareTargetChoice || (hasDefaultPair ? versions[0].id : '');

  const { data: comparison, isLoading: comparisonLoading } =
    useVersionComparison(
      siteId,
      typeKey,
      entryId,
      compareBaseVersionId,
      compareTargetVersionId,
      {
        enabled: Boolean(
          compareBaseVersionId &&
            compareTargetVersionId &&
            isEditing &&
            historyOpen &&
            versionTab === 'compare',
        ),
      },
    );

  return (
    <>
      <EditorPanelSection
        title={t('versions.title')}
        action={
          <Button
            variant="ghost"
            size="xs"
            className="-mr-2 text-muted-foreground hover:text-foreground"
            aria-expanded={historyOpen}
            onClick={() => setHistoryOpen(!historyOpen)}
          >
            {historyOpen ? t('versions.hide') : t('versions.show')}
            <CaretDown
              className={cn(
                'size-3.5 transition-transform duration-150 ease-out motion-reduce:transition-none',
                historyOpen && 'rotate-180',
              )}
            />
          </Button>
        }
      >
        {historyOpen && (
          <Tabs value={versionTab} onValueChange={setVersionTab}>
            <TabsList className="grid w-full grid-cols-2">
              <TabsTrigger value="history">
                <History className="size-4" />
                {t('versions.history')}
              </TabsTrigger>
              <TabsTrigger value="compare">
                <FileClock className="size-4" />
                {t('versions.compare')}
              </TabsTrigger>
            </TabsList>
            <TabsContent value="history" className="mt-4">
              <div className="space-y-3">
                {versions.length === 0 ? (
                  <p className="py-4 text-center text-sm text-muted-foreground">
                    {t('versions.empty')}
                  </p>
                ) : (
                  versions.map((version) => (
                    <div
                      key={version.id}
                      className="flex items-center justify-between gap-3 rounded-lg border border-border/60 bg-muted/20 px-4 py-3"
                    >
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="text-sm font-medium">
                            v{version.version_number}
                          </span>
                          <Badge className="text-xs">{version.stage_key}</Badge>
                        </div>
                        <div className="mt-1 text-xs text-muted-foreground">
                          {version.transition_kind} ·{' '}
                          {formatDateTime(version.created_at)}
                          {version.created_via &&
                            ` · ${t('versions.via', { source: version.created_via })}`}
                        </div>
                      </div>
                      {handleRestoreVersion && (
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => handleRestoreVersion(version.id)}
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          {t('versions.restore')}
                        </Button>
                      )}
                    </div>
                  ))
                )}
              </div>
            </TabsContent>
            <TabsContent value="compare" className="mt-4 space-y-4">
              <div className="grid gap-4">
                <div className="space-y-2">
                  <Label className="text-xs text-muted-foreground">
                    {t('versions.base')}
                  </Label>
                  <Select
                    value={compareBaseVersionId}
                    onValueChange={setCompareBaseVersionId}
                  >
                    <SelectTrigger>
                      <SelectValue placeholder={t('versions.select')} />
                    </SelectTrigger>
                    <SelectContent>
                      {versions.map((version) => (
                        <SelectItem key={version.id} value={version.id}>
                          {t('versions.version', {
                            number: version.version_number,
                          })}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-2">
                  <Label className="text-xs text-muted-foreground">
                    {t('versions.target')}
                  </Label>
                  <Select
                    value={compareTargetVersionId}
                    onValueChange={setCompareTargetVersionId}
                  >
                    <SelectTrigger>
                      <SelectValue placeholder={t('versions.select')} />
                    </SelectTrigger>
                    <SelectContent>
                      {versions.map((version) => (
                        <SelectItem key={version.id} value={version.id}>
                          {t('versions.version', {
                            number: version.version_number,
                          })}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>

              {compareBaseVersionId &&
                compareTargetVersionId &&
                comparisonLoading && (
                  <p className="border-t border-border/40 pt-4 text-sm text-muted-foreground">
                    {t('versions.comparing')}
                  </p>
                )}

              {comparison &&
                comparison.changed_field_keys.length === 0 &&
                comparison.changed_taxonomy_keys.length === 0 &&
                comparison.changed_settings.length === 0 && (
                  <p className="border-t border-border/40 pt-4 text-sm text-muted-foreground">
                    {t('versions.identical')}
                  </p>
                )}

              {comparison &&
                (comparison.changed_field_keys.length > 0 ||
                  comparison.changed_taxonomy_keys.length > 0 ||
                  comparison.changed_settings.length > 0) && (
                  <div className="space-y-4 border-t border-border/40 pt-4">
                    <div className="space-y-2">
                      <div className="text-xs font-semibold text-muted-foreground">
                        {t('versions.changedFields')}
                      </div>
                      <div className="flex flex-wrap gap-2">
                        {comparison.changed_field_keys.length > 0 ? (
                          comparison.changed_field_keys.map((fieldKey) => (
                            <Badge key={fieldKey}>
                              {schema.fields.find(
                                (field) => field.key === fieldKey,
                              )?.label || fieldKey}
                            </Badge>
                          ))
                        ) : (
                          <span className="text-sm text-muted-foreground">
                            {t('versions.none')}
                          </span>
                        )}
                      </div>
                    </div>
                    <div className="space-y-2">
                      <div className="text-xs font-semibold text-muted-foreground">
                        {t('versions.changedTaxonomies')}
                      </div>
                      <div className="flex flex-wrap gap-2">
                        {comparison.changed_taxonomy_keys.length > 0 ? (
                          comparison.changed_taxonomy_keys.map(
                            (taxonomyKey) => (
                              <Badge key={taxonomyKey}>{taxonomyKey}</Badge>
                            ),
                          )
                        ) : (
                          <span className="text-sm text-muted-foreground">
                            {t('versions.none')}
                          </span>
                        )}
                      </div>
                    </div>
                    {comparison.changed_settings.length > 0 && (
                      <div className="space-y-2">
                        <div className="text-xs font-semibold text-muted-foreground">
                          {t('versions.changedSettings')}
                        </div>
                        <div className="flex flex-wrap gap-2">
                          {comparison.changed_settings.map((setting) => (
                            <Badge key={setting}>
                              {t(`versions.settings.${setting}`)}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    )}
                    {/* Settings have no text to compare line by line. */}
                    {(comparison.changed_field_keys.length > 0 ||
                      comparison.changed_taxonomy_keys.length > 0) && (
                      <Button
                        variant="outline"
                        className="w-full"
                        onClick={() => setCompareDialogOpen(true)}
                      >
                        <FileClock className="h-4 w-4" />
                        {t('versions.viewDiff')}
                      </Button>
                    )}
                  </div>
                )}
            </TabsContent>
          </Tabs>
        )}
        {historyOpen && versionQuery.isLoading && (
          <p className="text-sm text-muted-foreground">
            {t('versions.loading')}
          </p>
        )}
        {historyOpen && versionQuery.isError && (
          <Button variant="outline" onClick={() => versionQuery.refetch()}>
            {t('versions.retry')}
          </Button>
        )}
        {historyOpen && versionQuery.hasNextPage && (
          <Button
            variant="outline"
            disabled={versionQuery.isFetchingNextPage}
            onClick={() => versionQuery.fetchNextPage()}
          >
            {versionQuery.isFetchingNextPage
              ? t('versions.loadingMore')
              : t('versions.loadOlder')}
          </Button>
        )}
      </EditorPanelSection>
      <Dialog open={compareDialogOpen} onOpenChange={setCompareDialogOpen}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{t('versions.comparison')}</DialogTitle>
            {comparison && (
              <DialogDescription className="flex items-center gap-2">
                <del className="rounded-sm bg-destructive-solid/15 px-1 text-destructive">
                  {t('versions.version', {
                    number: comparison.base_version.version_number,
                  })}
                </del>
                <span>→</span>
                <ins className="rounded-sm bg-success-solid/15 px-1 text-success no-underline">
                  {t('versions.version', {
                    number: comparison.target_version.version_number,
                  })}
                </ins>
              </DialogDescription>
            )}
          </DialogHeader>
          {comparison && (
            <div className="-mr-2 max-h-[70vh] space-y-6 overflow-y-auto overscroll-contain pr-2">
              {comparison.changed_field_keys.length > 0 && (
                <div className="space-y-4">
                  <div className="text-xs font-semibold text-muted-foreground">
                    {t('versions.changedFields')}
                  </div>
                  {comparison.changed_field_keys.map((fieldKey) => (
                    <VersionFieldDiff
                      key={fieldKey}
                      label={
                        schema.fields.find((field) => field.key === fieldKey)
                          ?.label || fieldKey
                      }
                      baseValue={comparison.base_version.document[fieldKey]}
                      targetValue={comparison.target_version.document[fieldKey]}
                    />
                  ))}
                </div>
              )}
              {comparison.changed_taxonomy_keys.length > 0 && (
                <div className="space-y-4">
                  <div className="text-xs font-semibold text-muted-foreground">
                    {t('versions.changedTaxonomies')}
                  </div>
                  {comparison.changed_taxonomy_keys.map((taxonomyKey) => (
                    <div key={taxonomyKey} className="space-y-1.5">
                      <div className="text-xs font-medium text-muted-foreground">
                        {taxonomyKey}
                      </div>
                      <div className="flex flex-wrap items-center gap-2 text-sm">
                        <del className="rounded-sm bg-destructive-solid/15 px-1 text-destructive">
                          {taxonomyTermNames(
                            comparison.base_taxonomies[taxonomyKey],
                          )}
                        </del>
                        <span className="text-muted-foreground">→</span>
                        <ins className="rounded-sm bg-success-solid/15 px-1 text-success no-underline">
                          {taxonomyTermNames(
                            comparison.target_taxonomies[taxonomyKey],
                          )}
                        </ins>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
});
