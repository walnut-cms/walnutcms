import {
  Check,
  Copy,
  CornersIn,
  CornersOut,
  DotsThree,
  DownloadSimple,
  Folder as FolderIcon,
  FolderPlus,
  Image as ImageIcon,
  ListBullets,
  MagnifyingGlass,
  PencilSimple,
  SquaresFour,
  Stack,
  Trash,
  Upload,
  X,
} from '@phosphor-icons/react';
import { useQueryClient } from '@tanstack/react-query';

import {
  lazy,
  memo,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  UploadDropzone,
  UploadProgressPanel,
  useAssetUpload,
} from '@/components/AssetDropzone';
import { AssetUsage } from '@/components/content/AssetUsage';
import {
  AssetTranslations,
  useHasSeveralLocales,
} from '@/components/localization/EntityTranslations';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  EmptyState,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Tabs, TabsCount, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
  invalidateAssetQueries,
  useAssetStats,
  useBulkDeleteAssets,
  useBulkMoveAssets,
  useDeleteAsset,
  useInfiniteAssets,
  useMoveAsset,
  useUpdateAsset,
} from '@/hooks/useAssets';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import {
  useCreateFolder,
  useDeleteFolder,
  useFolders,
  useRenameFolder,
} from '@/hooks/useFolders';
import { usePreference } from '@/hooks/usePreference';
import { useSiteStore } from '@/hooks/useSites';
import { useStableCallback } from '@/hooks/useStableCallback';
import { useUsageConfirm } from '@/hooks/useUsage';
import { i18n } from '@/i18n';
import type { Asset, AssetFolder } from '@/lib/api';
import { formatBytes, formatCount, formatLongDate } from '@/lib/format';
import { cn, errorMessage } from '@/lib/utils';

const ImageVariantEditor = lazy(() =>
  import('@/components/ImageVariantEditor').then((module) => ({
    default: module.ImageVariantEditor,
  })),
);

const ROOT = 'root';
const EMPTY_FOLDERS: AssetFolder[] = [];

type MediaKind = 'all' | 'image' | 'document';

type FolderNode = AssetFolder & { children: FolderNode[] };

function buildTree(folders: AssetFolder[]): FolderNode[] {
  const map = new Map<string, FolderNode>();
  for (const folder of folders) {
    map.set(folder.id, { ...folder, children: [] });
  }
  const roots: FolderNode[] = [];
  for (const folder of folders) {
    const node = map.get(folder.id);
    if (!node) continue;
    const parent = folder.parent_id ? map.get(folder.parent_id) : undefined;
    if (parent) {
      parent.children.push(node);
    } else {
      roots.push(node);
    }
  }
  return roots;
}

/** Depth-first flatten for the "move to folder" pickers, preserving depth. */
function flattenTree(
  nodes: FolderNode[],
  depth = 0,
): { id: string; name: string; depth: number }[] {
  return nodes.flatMap((node) => [
    { id: node.id, name: node.name, depth },
    ...flattenTree(node.children, depth + 1),
  ]);
}

/** Shared options for the two "move to folder" pickers. Indentation is done
 * with padding because plain spaces collapse in HTML. */
function FolderOptions({
  flatFolders,
}: {
  flatFolders: { id: string; name: string; depth: number }[];
}) {
  const { t } = useTranslation('assets');
  return (
    <>
      <SelectItem value={ROOT}>
        <span className="flex items-center gap-2">
          <FolderIcon className="h-4 w-4 text-muted-foreground" />
          {t('page.topLevelOption')}
        </span>
      </SelectItem>
      {flatFolders.map((f) => (
        <SelectItem key={f.id} value={f.id}>
          <span
            className="flex items-center gap-2"
            style={{ paddingLeft: f.depth * 14 }}
          >
            <FolderIcon className="h-4 w-4 text-muted-foreground" />
            {f.name}
          </span>
        </SelectItem>
      ))}
    </>
  );
}

function fileExtension(filename: string) {
  const dot = filename.lastIndexOf('.');
  if (dot === -1 || dot === filename.length - 1)
    return i18n.t('assets:page.fileFallback');
  return filename
    .slice(dot + 1)
    .toUpperCase()
    .slice(0, 5);
}

type AssetItemProps = {
  asset: Asset;
  isSelected: boolean;
  onActivate: (asset: Asset) => void;
  onToggleSelect: (id: string) => void;
};

/** The checkbox in an asset's corner. Hidden until hover on pointer devices,
 * unless something is selected (`data-selecting` on the grid). */
function AssetSelectToggle({
  asset,
  isSelected,
  onToggleSelect,
  className,
}: Omit<AssetItemProps, 'onActivate'> & { className: string }) {
  const { t } = useTranslation('assets');
  return (
    <button
      type="button"
      aria-label={isSelected ? t('page.deselect') : t('page.select')}
      onClick={() => onToggleSelect(asset.id)}
      className={cn(
        'absolute left-2 z-10 flex size-5 items-center justify-center rounded-sm border-2 after:absolute after:-inset-2',
        className,
        isSelected
          ? 'bg-primary border-primary text-primary-foreground opacity-100'
          : 'bg-background/80 border-muted-foreground/50 opacity-100 sm:opacity-0 sm:group-hover:opacity-100 sm:focus-visible:opacity-100 sm:[[data-selecting]_&]:opacity-100 [@media(hover:none)]:opacity-100',
      )}
    >
      {isSelected && <Check className="h-3 w-3" />}
    </button>
  );
}

function AssetPreview({
  asset,
  fit,
  className,
}: {
  asset: Asset;
  fit: boolean;
  className: string;
}) {
  return (
    <span
      className={cn(
        'flex shrink-0 items-center justify-center overflow-hidden bg-muted',
        className,
      )}
    >
      {asset.mime_type.startsWith('image/') ? (
        <img
          loading="lazy"
          decoding="async"
          src={asset.thumbnail?.url || asset.url}
          alt={asset.alt_text || asset.filename}
          className={cn(
            'size-full',
            fit ? 'object-scale-down' : 'object-cover',
          )}
        />
      ) : (
        <span className="truncate px-1 text-sm font-semibold text-muted-foreground">
          {fileExtension(asset.filename)}
        </span>
      )}
    </span>
  );
}

/** A filename that truncates its stem, so the extension stays readable. */
function AssetFileName({
  filename,
  className,
}: {
  filename: string;
  className: string;
}) {
  const dot = filename.lastIndexOf('.');
  if (dot <= 0) {
    return (
      <span className={cn('block truncate font-medium', className)}>
        {filename}
      </span>
    );
  }
  // The two visible halves are hidden from assistive tech, which reads the
  // whole name as one word instead.
  return (
    <span className={cn('flex min-w-0 font-medium', className)}>
      <span className="sr-only">{filename}</span>
      <span aria-hidden="true" className="truncate">
        {filename.slice(0, dot)}
      </span>
      <span aria-hidden="true" className="max-w-[45%] shrink-0 truncate">
        {filename.slice(dot)}
      </span>
    </span>
  );
}

function AssetDetails({ asset }: { asset: Asset }) {
  return (
    <span className="block shrink-0 truncate text-xs text-muted-foreground">
      {asset.width && asset.height ? `${asset.width}×${asset.height} · ` : ''}
      {formatBytes(asset.size_bytes)}
    </span>
  );
}

// The library can hold thousands of assets, so an item re-renders only when
// its own asset or selection changes. Whether any item is selected is shown by
// an attribute on the container instead of a prop, and items do not animate:
// a selection change across every item would otherwise start an animation on
// each one.
const AssetGridCard = memo(function AssetGridCard({
  asset,
  fit,
  isSelected,
  onActivate,
  onToggleSelect,
}: AssetItemProps & { fit: boolean }) {
  return (
    <Card
      className={cn(
        'group relative p-0 hover:border-input focus-within:ring-2 focus-within:ring-ring',
        isSelected && 'ring-2 ring-primary',
      )}
    >
      <AssetSelectToggle
        asset={asset}
        isSelected={isSelected}
        onToggleSelect={onToggleSelect}
        className="top-2"
      />
      <CardContent className="p-0 sm:px-0">
        <button
          type="button"
          onClick={() => onActivate(asset)}
          title={asset.filename}
          className="block w-full min-w-0 text-left"
        >
          <AssetPreview
            asset={asset}
            fit={fit}
            className="aspect-[4/3] w-full"
          />
          <span className="block min-w-0 space-y-0.5 border-t p-2.5">
            <AssetFileName filename={asset.filename} className="text-xs" />
            <AssetDetails asset={asset} />
          </span>
        </button>
      </CardContent>
    </Card>
  );
});

const AssetListRow = memo(function AssetListRow({
  asset,
  isSelected,
  onActivate,
  onToggleSelect,
}: AssetItemProps) {
  return (
    <div
      className={cn(
        'group relative border-b border-border bg-card last:border-0 focus-within:ring-2 focus-within:ring-inset focus-within:ring-ring',
        isSelected && 'ring-2 ring-inset ring-primary',
      )}
    >
      <AssetSelectToggle
        asset={asset}
        isSelected={isSelected}
        onToggleSelect={onToggleSelect}
        className="top-1/2 -translate-y-1/2"
      />
      <button
        type="button"
        onClick={() => onActivate(asset)}
        title={asset.filename}
        className="flex w-full min-w-0 items-center gap-3 py-2 pr-3 pl-10 text-left hover:bg-muted/40"
      >
        {/* Rows are too small to crop, so every preview fits. */}
        <AssetPreview asset={asset} fit className="size-12 rounded-md" />
        <span className="block min-w-0 flex-1 space-y-0.5 sm:flex sm:items-center sm:justify-between sm:gap-4">
          <AssetFileName filename={asset.filename} className="text-sm" />
          <AssetDetails asset={asset} />
        </span>
      </button>
    </div>
  );
});

function handlePageDragOver(event: React.DragEvent) {
  if (!event.dataTransfer.types.includes('Files')) return;
  event.preventDefault();
}

export function Assets() {
  const { t } = useTranslation(['assets', 'common']);
  const siteId = useSiteStore();
  const severalLocales = useHasSeveralLocales(siteId);
  const queryClient = useQueryClient();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const { confirmDeletion } = useUsageConfirm('assets', confirmDelete);
  const [view, setView] = usePreference(
    'cms_assets_view',
    ['grid', 'list'] as const,
    'grid',
  );
  const [preview, setPreview] = usePreference(
    'cms_assets_preview',
    ['fit', 'crop'] as const,
    'fit',
  );
  const list = view === 'list';
  const fit = preview === 'fit';
  const gridClass = list
    ? 'overflow-hidden rounded-xl border border-border'
    : 'grid grid-cols-2 gap-3 sm:grid-cols-[repeat(auto-fill,minmax(10rem,1fr))] sm:gap-4';
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search);
  const [mediaKind, setMediaKind] = useState<MediaKind>('all');
  const [selectedAsset, setSelectedAsset] = useState<Asset | null>(null);
  const [imageEditorOpen, setImageEditorOpen] = useState(false);
  const [altText, setAltText] = useState('');
  const [caption, setCaption] = useState('');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [uploadOpen, setUploadOpen] = useState(false);
  // Target folder for the upload dialog (ROOT sentinel = top level).
  const [uploadFolderId, setUploadFolderId] = useState<string>(ROOT);
  const [dragActive, setDragActive] = useState(false);
  const dragDepth = useRef(0);

  // The folder we're browsing; null means "All assets" (every folder).
  const [currentFolderId, setCurrentFolderId] = useState<string | null>(null);
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [renameTarget, setRenameTarget] = useState<AssetFolder | null>(null);
  const [renameName, setRenameName] = useState('');

  const foldersQuery = useFolders(siteId);
  const folders = foldersQuery.data ?? EMPTY_FOLDERS;
  const tree = useMemo(() => buildTree(folders), [folders]);
  const flatFolders = useMemo(() => flattenTree(tree), [tree]);
  const { data: stats } = useAssetStats(siteId);

  // Direct asset count per folder for the sidebar (keyed by folder id).
  const folderCounts = useMemo(() => {
    const map = new Map<string, number>();
    for (const entry of stats?.folders ?? []) {
      if (entry.folder_id) map.set(entry.folder_id, entry.count);
    }
    return map;
  }, [stats]);

  // If the current folder disappears (deleted in another tab, site switch),
  // fall back to "All assets" rather than showing an orphaned location.
  useEffect(() => {
    if (
      currentFolderId &&
      foldersQuery.isSuccess &&
      !foldersQuery.data.some((f) => f.id === currentFolderId)
    ) {
      setCurrentFolderId(null);
    }
  }, [currentFolderId, foldersQuery.isSuccess, foldersQuery.data]);

  const currentFolder = currentFolderId
    ? folders.find((f) => f.id === currentFolderId)
    : undefined;

  const {
    data: pages,
    isLoading,
    isError,
    refetch,
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
  } = useInfiniteAssets(
    {
      siteId,
      search: debouncedSearch || undefined,
      folderId: currentFolderId ?? undefined,
      type: mediaKind === 'all' ? undefined : mediaKind,
    },
    { pageSize: 50 },
  );
  const data = useMemo(
    () =>
      pages
        ? {
            items: [
              ...new Map(
                pages.pages
                  .flatMap((page) => page.items)
                  .map((asset) => [asset.id, asset]),
              ).values(),
            ],
            total: pages.pages[0]?.total ?? 0,
            hasMore: hasNextPage,
          }
        : undefined,
    [pages, hasNextPage],
  );

  const deleteAsset = useDeleteAsset();
  const updateAsset = useUpdateAsset();
  const bulkDelete = useBulkDeleteAssets();
  const moveAsset = useMoveAsset();
  const bulkMove = useBulkMoveAssets();
  const createFolder = useCreateFolder();
  const renameFolder = useRenameFolder();
  const deleteFolder = useDeleteFolder();

  const navigateTo = (folderId: string | null) => {
    setCurrentFolderId(folderId);
    setSelectedIds(new Set());
  };

  const { uploads, uploadFiles, clearCompleted, clearAll } = useAssetUpload({
    siteId,
    onUploadComplete: () => invalidateAssetQueries(queryClient),
  });

  const openUploadDialog = () => {
    setUploadFolderId(currentFolderId ?? ROOT);
    setUploadOpen(true);
  };

  const resetPageDragState = useCallback(() => {
    dragDepth.current = 0;
    setDragActive(false);
  }, []);

  // An OS-level file drag can end outside the page's React tree, especially
  // when a request fails while the browser is still finishing the drop. Reset
  // in the capture phase so the full-page overlay can never remain latched.
  useEffect(() => {
    window.addEventListener('drop', resetPageDragState, true);
    window.addEventListener('dragend', resetPageDragState, true);
    window.addEventListener('blur', resetPageDragState);
    return () => {
      window.removeEventListener('drop', resetPageDragState, true);
      window.removeEventListener('dragend', resetPageDragState, true);
      window.removeEventListener('blur', resetPageDragState);
    };
  }, [resetPageDragState]);

  // Page-wide drag & drop: dropping anywhere uploads to the folder being
  // viewed. A depth counter avoids overlay flicker from child drag events.
  const handlePageDragEnter = (e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    dragDepth.current += 1;
    setDragActive(true);
  };

  const handlePageDragLeave = (e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    dragDepth.current -= 1;
    if (dragDepth.current <= 0) {
      dragDepth.current = 0;
      setDragActive(false);
    }
  };

  const handlePageDrop = (e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    resetPageDragState();
    if (e.dataTransfer.files.length > 0) {
      void uploadFiles(e.dataTransfer.files, currentFolderId);
    }
  };

  const handleDelete = async () => {
    if (!selectedAsset) return;
    const confirmed = await confirmDeletion([selectedAsset.id], {
      title: t('common:confirm.deleteTitle', {
        subject: selectedAsset.filename,
      }),
      description: t('page.deleteDescription'),
    });
    if (!confirmed) return;
    try {
      const result = await deleteAsset.mutateAsync({
        siteId,
        id: selectedAsset.id,
      });
      toast.success(
        result.status === 'pending'
          ? t('page.deleteQueued')
          : t('page.deleted'),
      );
      setSelectedAsset(null);
    } catch (error) {
      toast.error(errorMessage(error, t('page.deleteFailed')));
    }
  };

  const handleBulkDelete = async () => {
    if (selectedIds.size === 0) return;
    const ids = Array.from(selectedIds);
    const confirmed = await confirmDeletion(ids, {
      title: t('page.bulkDeleteTitle', { count: ids.length }),
      description: t('page.bulkDeleteDescription'),
    });
    if (!confirmed) return;
    try {
      const result = await bulkDelete.mutateAsync({ siteId, ids });
      toast.success(
        result.pending > 0
          ? t('page.bulkDeletedPartial', {
              deleted: formatCount(result.deleted),
              count: result.pending,
            })
          : t('page.bulkDeleted', { count: result.deleted }),
      );
      setSelectedIds(new Set());
    } catch (error) {
      toast.error(errorMessage(error, t('page.bulkDeleteFailed')));
    }
  };

  const handleDownloadSelected = () => {
    const items = (data?.items ?? []).filter((a) => selectedIds.has(a.id));
    for (const asset of items) {
      const link = document.createElement('a');
      link.href = asset.url;
      link.download = asset.filename;
      link.rel = 'noopener';
      document.body.appendChild(link);
      link.click();
      link.remove();
    }
    toast.success(t('page.downloading', { count: items.length }));
  };

  const handleMoveSelected = async (target: string) => {
    if (selectedIds.size === 0) return;
    const folderId = target === ROOT ? null : target;
    try {
      const result = await bulkMove.mutateAsync({
        siteId,
        ids: Array.from(selectedIds),
        folderId,
      });
      toast.success(t('page.moved', { count: result.moved }));
      setSelectedIds(new Set());
    } catch {
      toast.error(t('page.moveManyFailed'));
    }
  };

  const handleCreateFolder = async () => {
    const name = newFolderName.trim();
    if (!name) return;
    try {
      await createFolder.mutateAsync({
        siteId,
        name,
        parentId: currentFolderId,
      });
      toast.success(t('folders.created'));
      setNewFolderOpen(false);
      setNewFolderName('');
    } catch {
      toast.error(t('folders.createFailed'));
    }
  };

  const handleRenameFolder = async () => {
    if (!renameTarget) return;
    const name = renameName.trim();
    if (!name) return;
    try {
      await renameFolder.mutateAsync({ siteId, id: renameTarget.id, name });
      toast.success(t('folders.renamed'));
      setRenameTarget(null);
    } catch {
      toast.error(t('folders.renameFailed'));
    }
  };

  const handleDeleteFolder = async (folder: AssetFolder) => {
    const confirmed = await confirmDelete({
      title: t('folders.deleteTitle', { name: folder.name }),
      description: t('folders.deleteDescription'),
    });
    if (!confirmed) return;
    try {
      await deleteFolder.mutateAsync({ siteId, id: folder.id });
      toast.success(t('folders.deleted'));
    } catch {
      toast.error(t('folders.deleteFailed'));
    }
  };

  const toggleSelect = useCallback((id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }, []);

  const openAssetDetail = (asset: Asset) => {
    setSelectedAsset(asset);
    setAltText(asset.alt_text || '');
    setCaption(asset.caption || '');
  };

  // While any asset is selected, clicking a card toggles it instead of
  // opening it.
  const activateAsset = useStableCallback((asset: Asset) => {
    if (selectedIds.size > 0) toggleSelect(asset.id);
    else openAssetDetail(asset);
  });

  const handleUpdateAlt = async () => {
    if (!selectedAsset) return;
    try {
      const updated = await updateAsset.mutateAsync({
        siteId,
        id: selectedAsset.id,
        alt_text: altText,
        caption,
      });
      setSelectedAsset(updated);
      toast.success(t('page.updated'));
    } catch {
      toast.error(t('page.updateFailed'));
    }
  };

  const copyUrl = () => {
    if (selectedAsset) {
      navigator.clipboard.writeText(selectedAsset.url);
      toast.success(t('page.urlCopied'));
    }
  };

  const isAllSelected =
    data?.items &&
    data.items.length > 0 &&
    selectedIds.size === data.items.length;

  const locationLabel = currentFolder?.name ?? t('folders.all');
  const hasSelection = selectedIds.size > 0;

  const tabs: { value: MediaKind; label: string; count?: number }[] = [
    { value: 'all', label: t('page.tabs.all'), count: stats?.total },
    { value: 'image', label: t('page.tabs.image'), count: stats?.types.image },
    {
      value: 'document',
      label: t('page.tabs.document'),
      count: stats?.types.document,
    },
  ];

  const renderFolderRow = (node: FolderNode, depth: number) => {
    const isActive = currentFolderId === node.id;
    const count = folderCounts.get(node.id) ?? 0;
    return (
      <div key={node.id}>
        <div
          className={cn(
            'group flex items-center gap-1 rounded-md py-1.5 pr-1 text-sm transition-colors',
            isActive
              ? 'bg-muted font-medium text-foreground'
              : 'text-muted-foreground hover:bg-muted/50 hover:text-foreground',
          )}
          style={{ paddingLeft: 10 + depth * 16 }}
        >
          <button
            type="button"
            className="flex min-w-0 flex-1 items-center gap-2 text-left"
            onClick={() => navigateTo(node.id)}
          >
            <FolderIcon className="h-4 w-4 shrink-0" />
            <span className="truncate">{node.name}</span>
          </button>
          <span className="shrink-0 text-xs tabular-nums text-muted-foreground group-hover:hidden">
            {count}
          </span>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('folders.actionsFor', { name: node.name })}
                className="hidden h-6 w-6 shrink-0 group-hover:inline-flex data-[state=open]:inline-flex"
              >
                <DotsThree className="h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                onClick={() => {
                  setRenameTarget(node);
                  setRenameName(node.name);
                }}
              >
                <PencilSimple className="h-4 w-4" />
                {t('folders.rename')}
              </DropdownMenuItem>
              <DropdownMenuItem
                className="text-destructive focus:text-destructive"
                onClick={() => handleDeleteFolder(node)}
              >
                <Trash className="h-4 w-4" />
                {t('common:actions.delete')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
        {node.children.map((child) => renderFolderRow(child, depth + 1))}
      </div>
    );
  };

  return (
    <Page
      onDragEnter={handlePageDragEnter}
      onDragLeave={handlePageDragLeave}
      onDragOver={handlePageDragOver}
      onDrop={handlePageDrop}
      onPointerDownCapture={() => {
        if (dragActive) resetPageDragState();
      }}
    >
      {dragActive && (
        <div className="pointer-events-none fixed inset-0 z-50 flex items-center justify-center bg-background/80 backdrop-blur-sm">
          <div className="flex flex-col items-center gap-3 rounded-xl border-2 border-dashed border-primary bg-primary/5 px-14 py-10">
            <Upload className="h-8 w-8 text-primary" />
            <p className="text-sm font-medium">
              <Trans
                t={t}
                i18nKey="page.dropTo"
                values={{
                  folder: currentFolder?.name ?? t('folders.topLevel'),
                }}
                components={{ folder: <span className="font-semibold" /> }}
              />
            </p>
          </div>
        </div>
      )}

      <PageHeader>
        <PageHeading>
          <PageTitle>{t('page.title')}</PageTitle>
          <PageDescription>
            {stats
              ? t('page.summary', {
                  count: stats.total,
                  size: formatBytes(stats.total_bytes),
                })
              : t('page.description')}
          </PageDescription>
        </PageHeading>
        <PageActions>
          <Button variant="outline" onClick={() => setNewFolderOpen(true)}>
            <FolderPlus className="h-4 w-4" />
            {t('folders.new')}
          </Button>
          <Button onClick={openUploadDialog}>
            <Upload className="h-4 w-4" />
            {t('page.upload')}
          </Button>
        </PageActions>
      </PageHeader>

      <Tabs
        value={mediaKind}
        onValueChange={(value) => {
          if (value !== 'all' && value !== 'image' && value !== 'document') {
            return;
          }
          setMediaKind(value);
          setSelectedIds(new Set());
        }}
      >
        <TabsList aria-label={t('page.tabs.label')} className="max-w-full">
          {tabs.map((tab) => (
            <TabsTrigger key={tab.value} value={tab.value}>
              {tab.label}
              {typeof tab.count === 'number' && (
                <TabsCount>{tab.count}</TabsCount>
              )}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      <div
        className={cn(
          'grid min-w-0 gap-6',
          folders.length > 0 &&
            'md:grid-cols-[180px_minmax(0,1fr)] xl:grid-cols-[220px_minmax(0,1fr)]',
        )}
      >
        {folders.length > 0 && (
          <aside className="space-y-1">
            <div className="px-2 pb-1 text-xs font-medium text-muted-foreground">
              {t('folders.title')}
            </div>
            <div
              className={cn(
                'flex items-center gap-2 rounded-md py-1.5 pl-2.5 pr-2 text-sm transition-colors',
                currentFolderId === null
                  ? 'bg-muted font-medium text-foreground'
                  : 'text-muted-foreground hover:bg-muted/50 hover:text-foreground',
              )}
            >
              <button
                type="button"
                onClick={() => navigateTo(null)}
                className="flex min-w-0 flex-1 items-center gap-2 text-left"
              >
                <Stack className="h-4 w-4 shrink-0" />
                {t('folders.all')}
              </button>
            </div>
            {tree.map((node) => renderFolderRow(node, 0))}
          </aside>
        )}

        <div className="min-w-0 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="relative min-w-36 flex-1 sm:max-w-xs">
              <MagnifyingGlass className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
              <Input
                type="search"
                aria-label={t('page.search')}
                placeholder={
                  currentFolder
                    ? t('page.searchIn', { name: currentFolder.name })
                    : t('page.search')
                }
                value={search}
                onChange={(e) => {
                  setSearch(e.target.value);
                  setSelectedIds(new Set());
                }}
                className="pl-9 h-9"
              />
            </div>
            {!hasSelection && (
              <div className="flex items-center gap-1">
                {!list && (
                  <Button
                    variant="ghost"
                    size="icon"
                    title={fit ? t('page.crop') : t('page.fit')}
                    aria-label={fit ? t('page.crop') : t('page.fit')}
                    onClick={() => setPreview(fit ? 'crop' : 'fit')}
                  >
                    {fit ? <CornersOut /> : <CornersIn />}
                  </Button>
                )}
                <Button
                  variant={list ? 'ghost' : 'secondary'}
                  size="icon"
                  aria-label={t('page.grid')}
                  aria-pressed={!list}
                  onClick={() => setView('grid')}
                >
                  <SquaresFour />
                </Button>
                <Button
                  variant={list ? 'secondary' : 'ghost'}
                  size="icon"
                  aria-label={t('page.list')}
                  aria-pressed={list}
                  onClick={() => setView('list')}
                >
                  <ListBullets />
                </Button>
              </div>
            )}
            {hasSelection ? (
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm text-muted-foreground">
                  {t('page.selected', { count: selectedIds.size })}
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() =>
                    setSelectedIds(
                      isAllSelected
                        ? new Set()
                        : new Set((data?.items ?? []).map((a) => a.id)),
                    )
                  }
                >
                  {isAllSelected ? t('page.deselectAll') : t('page.selectAll')}
                </Button>
                <Select onValueChange={handleMoveSelected}>
                  <SelectTrigger size="sm" className="w-44">
                    <SelectValue placeholder={t('page.moveTo')} />
                  </SelectTrigger>
                  <SelectContent>
                    <FolderOptions flatFolders={flatFolders} />
                  </SelectContent>
                </Select>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={handleDownloadSelected}
                >
                  <DownloadSimple className="h-4 w-4" />
                  {t('page.download')}
                </Button>
                <Button
                  variant="destructive"
                  size="sm"
                  disabled={bulkDelete.isPending}
                  onClick={() => void handleBulkDelete()}
                >
                  <Trash className="h-4 w-4" />
                  {bulkDelete.isPending
                    ? t('page.deleting')
                    : t('common:actions.delete')}
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8"
                  aria-label={t('page.clearSelection')}
                  onClick={() => setSelectedIds(new Set())}
                >
                  <X className="h-4 w-4" />
                </Button>
              </div>
            ) : (
              // The unfiltered site total is in the page description, so
              // this count only appears when it says something narrower.
              (currentFolder || debouncedSearch) && (
                <div className="text-sm text-muted-foreground">
                  {locationLabel}
                  {typeof data?.total === 'number' &&
                    ` · ${formatCount(data.total)}`}
                </div>
              )
            )}
          </div>

          {isError && !pages ? (
            <EmptyState role="alert">
              <EmptyStateTitle>{t('page.loadFailed')}</EmptyStateTitle>
              <Button
                variant="outline"
                className="mt-4"
                onClick={() => void refetch()}
              >
                {t('common:actions.retry')}
              </Button>
            </EmptyState>
          ) : isLoading ? (
            <div className={gridClass}>
              {[...Array(8)].map((_, i) => (
                <Skeleton key={i} className={list ? 'h-16' : 'aspect-[4/3]'} />
              ))}
            </div>
          ) : data?.items && data.items.length > 0 ? (
            <div
              data-selecting={hasSelection || undefined}
              className={gridClass}
            >
              {data.items.map((asset) =>
                list ? (
                  <AssetListRow
                    key={asset.id}
                    asset={asset}
                    isSelected={selectedIds.has(asset.id)}
                    onActivate={activateAsset}
                    onToggleSelect={toggleSelect}
                  />
                ) : (
                  <AssetGridCard
                    key={asset.id}
                    asset={asset}
                    fit={fit}
                    isSelected={selectedIds.has(asset.id)}
                    onActivate={activateAsset}
                    onToggleSelect={toggleSelect}
                  />
                ),
              )}
            </div>
          ) : (
            <EmptyState>
              {debouncedSearch || mediaKind !== 'all' ? (
                <>
                  <EmptyStateIcon>
                    <MagnifyingGlass />
                  </EmptyStateIcon>
                  <EmptyStateTitle>{t('page.noMatches')}</EmptyStateTitle>
                  <Button
                    variant="outline"
                    className="mt-4"
                    onClick={() => {
                      setSearch('');
                      setMediaKind('all');
                      setSelectedIds(new Set());
                    }}
                  >
                    {t('page.reset')}
                  </Button>
                </>
              ) : (
                <>
                  <EmptyStateIcon>
                    <ImageIcon />
                  </EmptyStateIcon>
                  <EmptyStateTitle>
                    {currentFolder ? t('folders.empty') : t('page.empty')}
                  </EmptyStateTitle>
                  <Button
                    variant="outline"
                    size="sm"
                    className="mt-4"
                    onClick={openUploadDialog}
                  >
                    {currentFolder
                      ? t('folders.uploadHere')
                      : t('page.uploadFirst')}
                  </Button>
                </>
              )}
            </EmptyState>
          )}

          {data?.hasMore && (
            <div className="flex justify-center pt-4 pb-8">
              <Button
                variant="outline"
                onClick={() => {
                  if (!isFetchingNextPage)
                    void fetchNextPage({ cancelRefetch: false });
                }}
                disabled={isFetchingNextPage}
              >
                {isFetchingNextPage
                  ? t('common:loading')
                  : isFetchNextPageError
                    ? t('page.retryMore')
                    : t('picker.loadMore')}
              </Button>
            </div>
          )}
        </div>
      </div>

      <Dialog open={uploadOpen} onOpenChange={setUploadOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t('page.uploadTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label>{t('page.uploadTo')}</Label>
              <Select value={uploadFolderId} onValueChange={setUploadFolderId}>
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <FolderOptions flatFolders={flatFolders} />
                </SelectContent>
              </Select>
            </div>
            <UploadDropzone
              onFiles={(files) => {
                void uploadFiles(
                  files,
                  uploadFolderId === ROOT ? null : uploadFolderId,
                );
                setUploadOpen(false);
              }}
            />
            <p className="text-xs text-muted-foreground">
              {t('page.uploadTip')}
            </p>
          </div>
        </DialogContent>
      </Dialog>

      <UploadProgressPanel
        uploads={uploads}
        onClearCompleted={clearCompleted}
        onClearAll={clearAll}
      />

      <Dialog open={newFolderOpen} onOpenChange={setNewFolderOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('folders.new')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="folder-name">{t('folders.name')}</Label>
            <Input
              id="folder-name"
              value={newFolderName}
              autoFocus
              onChange={(e) => setNewFolderName(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && handleCreateFolder()}
              placeholder={t('folders.namePlaceholder')}
            />
            <p className="text-xs text-muted-foreground">
              <Trans
                t={t}
                i18nKey="folders.createdIn"
                values={{
                  folder: currentFolder?.name ?? t('folders.topLevel'),
                }}
                components={{
                  folder: <span className="font-medium text-foreground" />,
                }}
              />
            </p>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setNewFolderOpen(false)}>
              {t('common:actions.cancel')}
            </Button>
            <Button
              onClick={handleCreateFolder}
              disabled={createFolder.isPending || !newFolderName.trim()}
            >
              {t('folders.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={!!renameTarget}
        onOpenChange={(open) => !open && setRenameTarget(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('folders.renameTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="rename-folder">{t('folders.name')}</Label>
            <Input
              id="rename-folder"
              value={renameName}
              autoFocus
              onChange={(e) => setRenameName(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && handleRenameFolder()}
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRenameTarget(null)}>
              {t('common:actions.cancel')}
            </Button>
            <Button
              onClick={handleRenameFolder}
              disabled={renameFolder.isPending || !renameName.trim()}
            >
              {t('common:actions.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={!!selectedAsset}
        onOpenChange={() => setSelectedAsset(null)}
      >
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-5xl">
          <DialogHeader>
            <DialogTitle>{t('details.title')}</DialogTitle>
          </DialogHeader>
          {selectedAsset && (
            <div
              className={cn(
                'min-w-0 gap-6',
                selectedAsset.mime_type.startsWith('image/')
                  ? 'grid md:grid-cols-[minmax(16rem,0.9fr)_minmax(0,1.35fr)]'
                  : 'mx-auto w-full max-w-2xl',
              )}
            >
              {selectedAsset.mime_type.startsWith('image/') && (
                <div className="min-w-0 space-y-3 md:sticky md:top-0 md:self-start">
                  <div className="flex min-h-64 items-center justify-center rounded-lg bg-muted/40 p-4">
                    <img
                      loading="lazy"
                      decoding="async"
                      src={selectedAsset.url}
                      alt={selectedAsset.alt_text || selectedAsset.filename}
                      className="image-outline max-h-[26rem] max-w-full rounded-md object-contain"
                    />
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => setImageEditorOpen(true)}
                    className="w-full"
                  >
                    <PencilSimple className="h-4 w-4" />
                    {t('variants.title')}
                  </Button>
                  {selectedAsset.transformable === false && (
                    <p className="text-xs text-muted-foreground">
                      {selectedAsset.transform_block_reason === 'animated'
                        ? t('details.blocked.animated')
                        : selectedAsset.transform_block_reason === 'pixel_limit'
                          ? t('variants.blocked.pixelLimit')
                          : t('details.blocked.format')}
                    </p>
                  )}
                </div>
              )}
              <div className="min-w-0 space-y-4">
                <div className="grid grid-cols-2 gap-x-6 gap-y-3 text-sm sm:grid-cols-3">
                  <div className="min-w-0 sm:col-span-2">
                    <span className="text-muted-foreground">
                      {t('details.filename')}
                    </span>
                    <p className="break-all font-medium">
                      {selectedAsset.filename}
                    </p>
                  </div>
                  <div>
                    <span className="text-muted-foreground">
                      {t('details.size')}
                    </span>
                    <p className="font-medium">
                      {formatBytes(selectedAsset.size_bytes)}
                    </p>
                  </div>
                  <div className="min-w-0">
                    <span className="text-muted-foreground">
                      {t('details.type')}
                    </span>
                    <p className="break-all font-medium">
                      {selectedAsset.mime_type}
                    </p>
                  </div>
                  <div>
                    <span className="text-muted-foreground">
                      {t('details.uploaded')}
                    </span>
                    <p className="font-medium">
                      {formatLongDate(selectedAsset.created_at)}
                    </p>
                  </div>
                  {selectedAsset.width && selectedAsset.height && (
                    <div>
                      <span className="text-muted-foreground">
                        {t('details.dimensions')}
                      </span>
                      <p className="font-medium">
                        {t('variants.dimensions', {
                          width: formatCount(selectedAsset.width),
                          height: formatCount(selectedAsset.height),
                        })}
                      </p>
                    </div>
                  )}
                </div>
                <div className="space-y-2">
                  <Label>{t('details.folder')}</Label>
                  <Select
                    value={selectedAsset.folder_id ?? ROOT}
                    onValueChange={async (value) => {
                      const folderId = value === ROOT ? null : value;
                      try {
                        await moveAsset.mutateAsync({
                          siteId,
                          id: selectedAsset.id,
                          folderId,
                        });
                        setSelectedAsset({
                          ...selectedAsset,
                          folder_id: folderId,
                        });
                        toast.success(t('details.moved'));
                      } catch {
                        toast.error(t('details.moveFailed'));
                      }
                    }}
                  >
                    <SelectTrigger className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <FolderOptions flatFolders={flatFolders} />
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-2">
                  <Label htmlFor="asset-alt-text">
                    {t('translations.altText')}
                  </Label>
                  <Input
                    id="asset-alt-text"
                    value={altText}
                    onChange={(e) => setAltText(e.target.value)}
                    placeholder={t('details.altPlaceholder')}
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="asset-caption">
                    {t('translations.caption')}
                  </Label>
                  <Input
                    id="asset-caption"
                    value={caption}
                    onChange={(e) => setCaption(e.target.value)}
                    placeholder={t('details.captionPlaceholder')}
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="asset-url">{t('picker.url')}</Label>
                  <div className="flex gap-2">
                    <Input id="asset-url" value={selectedAsset.url} readOnly />
                    <Button
                      type="button"
                      variant="outline"
                      size="icon"
                      aria-label={t('details.copyUrl')}
                      onClick={copyUrl}
                    >
                      <Copy className="h-4 w-4" />
                    </Button>
                  </div>
                </div>
                <AssetUsage siteId={siteId} assetId={selectedAsset.id} />
                <div className="flex flex-col-reverse gap-2 border-t pt-4 sm:flex-row sm:items-center sm:justify-between">
                  <Button variant="destructive" onClick={handleDelete}>
                    <Trash className="h-4 w-4" />
                    {t('common:actions.delete')}
                  </Button>
                  <Button onClick={handleUpdateAlt}>{t('details.save')}</Button>
                </div>
                {severalLocales && (
                  <section className="space-y-3 border-t pt-4">
                    <div className="space-y-0.5">
                      <h3 className="text-sm font-medium">
                        {t('common:translations.sectionTitle')}
                      </h3>
                      <p className="text-sm text-muted-foreground">
                        {t('translations.intro')}
                      </p>
                    </div>
                    <AssetTranslations siteId={siteId} asset={selectedAsset} />
                  </section>
                )}
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>

      {imageEditorOpen && selectedAsset?.mime_type.startsWith('image/') && (
        <Suspense fallback={null}>
          <ImageVariantEditor
            open={imageEditorOpen}
            onOpenChange={setImageEditorOpen}
            siteId={siteId}
            asset={selectedAsset}
            onAssetChange={setSelectedAsset}
          />
        </Suspense>
      )}
      {confirmDeleteDialog}
    </Page>
  );
}
