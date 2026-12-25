import {
  Check,
  CircleNotch,
  Image as ImageIcon,
  Link as LinkIcon,
  MagnifyingGlass,
  UploadSimple,
} from '@phosphor-icons/react';
import { useEffect, useMemo, useReducer, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { useInfiniteAssets, useUploadAsset } from '@/hooks/useAssets';
import type { Asset } from '@/lib/api';
import { cn, errorMessage, sanitizeUrl } from '@/lib/utils';
import { UploadDropzone } from './AssetDropzone';
import { Button } from './ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from './ui/dialog';
import { Input } from './ui/input';
import { Label } from './ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from './ui/select';
import { Tabs, TabsContent, TabsList, TabsTrigger } from './ui/tabs';

export type MediaPickerSource = 'library' | 'upload' | 'url';

type MediaPickerDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  siteId: string;
  title?: string;
  sources?: MediaPickerSource[];
  selectedAssetId?: string;
  onSelectAsset: (asset: Asset, renditionUrl?: string) => void;
  onSelectUrl?: (url: string) => void;
  allowVariantSelection?: boolean;
};

const DEFAULT_SOURCES: MediaPickerSource[] = ['library', 'upload'];

type MediaPickerState = {
  tab: MediaPickerSource;
  search: string;
  debouncedSearch: string;
  pendingId: string | null;
  pendingVariant: string;
  imageUrl: string;
  uploading: boolean;
};

type MediaPickerAction =
  | {
      type: 'reset';
      defaultTab: MediaPickerSource;
      selectedAssetId?: string;
    }
  | {
      type: 'opened';
      defaultTab: MediaPickerSource;
      selectedAssetId?: string;
    }
  | { type: 'tabChanged'; value: MediaPickerSource }
  | { type: 'searchChanged'; value: string }
  | { type: 'searchDebounced'; value: string }
  | { type: 'assetSelected'; assetId: string }
  | { type: 'variantChanged'; value: string }
  | { type: 'urlChanged'; value: string }
  | { type: 'uploadStarted' }
  | { type: 'uploadFinished' };

function createMediaPickerState(
  defaultTab: MediaPickerSource,
  selectedAssetId?: string,
): MediaPickerState {
  return {
    tab: defaultTab,
    search: '',
    debouncedSearch: '',
    pendingId: selectedAssetId || null,
    pendingVariant: 'original',
    imageUrl: '',
    uploading: false,
  };
}

function mediaPickerReducer(
  state: MediaPickerState,
  action: MediaPickerAction,
): MediaPickerState {
  switch (action.type) {
    case 'reset':
      return createMediaPickerState(action.defaultTab, action.selectedAssetId);
    case 'opened':
      return {
        ...state,
        tab: action.defaultTab,
        pendingId: action.selectedAssetId || null,
        pendingVariant: 'original',
      };
    case 'tabChanged':
      return { ...state, tab: action.value };
    case 'searchChanged':
      return { ...state, search: action.value };
    case 'searchDebounced':
      return { ...state, debouncedSearch: action.value };
    case 'assetSelected':
      return {
        ...state,
        pendingId: action.assetId,
        pendingVariant: 'original',
      };
    case 'variantChanged':
      return { ...state, pendingVariant: action.value };
    case 'urlChanged':
      return { ...state, imageUrl: action.value };
    case 'uploadStarted':
      return { ...state, uploading: true };
    case 'uploadFinished':
      return { ...state, uploading: false };
  }
}

export function MediaPickerDialog({
  open,
  onOpenChange,
  siteId,
  title,
  sources = DEFAULT_SOURCES,
  selectedAssetId,
  onSelectAsset,
  onSelectUrl,
  allowVariantSelection = false,
}: MediaPickerDialogProps) {
  const { t } = useTranslation(['assets', 'common']);
  const enabledSources = useMemo(() => {
    const allowed = new Set(sources);
    if (!onSelectUrl) allowed.delete('url');
    return (['library', 'upload', 'url'] as MediaPickerSource[]).filter((s) =>
      allowed.has(s),
    );
  }, [sources, onSelectUrl]);

  const defaultTab = enabledSources[0] || 'library';
  const [pickerState, dispatch] = useReducer(
    mediaPickerReducer,
    undefined,
    () => createMediaPickerState(defaultTab, selectedAssetId),
  );
  const {
    tab,
    search,
    debouncedSearch,
    pendingId,
    pendingVariant,
    imageUrl,
    uploading,
  } = pickerState;
  const openRef = useRef(open);
  const uploadGenerationRef = useRef(0);

  useEffect(() => {
    openRef.current = open;
    if (!open) uploadGenerationRef.current += 1;
  }, [open]);

  useEffect(
    () => () => {
      openRef.current = false;
      uploadGenerationRef.current += 1;
    },
    [],
  );

  useEffect(() => {
    const timer = window.setTimeout(
      () => dispatch({ type: 'searchDebounced', value: search.trim() }),
      250,
    );
    return () => window.clearTimeout(timer);
  }, [search]);

  const {
    data: assetPages,
    isLoading,
    isFetchingNextPage,
    hasNextPage,
    fetchNextPage,
  } = useInfiniteAssets(
    { siteId, type: 'image', search: debouncedSearch || undefined },
    { enabled: open && Boolean(siteId), pageSize: 24 },
  );
  const assets = assetPages?.pages.flatMap((page) => page.items) || [];
  const uploadAsset = useUploadAsset();

  const resetTransient = () => {
    dispatch({ type: 'reset', defaultTab, selectedAssetId });
  };

  const handleOpenChange = (next: boolean) => {
    openRef.current = next;
    if (!next) {
      uploadGenerationRef.current += 1;
      resetTransient();
    } else {
      dispatch({ type: 'opened', defaultTab, selectedAssetId });
    }
    onOpenChange(next);
  };

  const confirmAsset = (asset: Asset) => {
    const renditionUrl =
      pendingVariant === 'original'
        ? asset.url
        : asset.variants?.[pendingVariant]?.url || asset.url;
    onSelectAsset(asset, renditionUrl);
    handleOpenChange(false);
  };

  const handleConfirmLibrary = () => {
    const asset = assets.find((item) => item.id === pendingId);
    if (!asset) {
      toast.error(t('picker.selectFirst'));
      return;
    }
    confirmAsset(asset);
  };

  const handleUploadFiles = async (files: File[]) => {
    const imageFiles = files.filter((file) => file.type.startsWith('image/'));
    if (imageFiles.length === 0) {
      toast.error(t('picker.notImage'));
      return;
    }

    const uploadGeneration = ++uploadGenerationRef.current;
    dispatch({ type: 'uploadStarted' });
    try {
      const uploaded = await uploadAsset.mutateAsync({
        siteId,
        file: imageFiles[0],
      });
      if (
        !openRef.current ||
        uploadGeneration !== uploadGenerationRef.current
      ) {
        return;
      }
      toast.success(t('picker.uploaded'));
      confirmAsset(uploaded);
    } catch (error) {
      if (openRef.current && uploadGeneration === uploadGenerationRef.current) {
        toast.error(errorMessage(error, t('upload.failed')));
      }
    } finally {
      if (openRef.current && uploadGeneration === uploadGenerationRef.current) {
        dispatch({ type: 'uploadFinished' });
      }
    }
  };

  const handleConfirmUrl = () => {
    const safeUrl = sanitizeUrl(imageUrl.trim());
    if (!safeUrl || !onSelectUrl) {
      toast.error(t('picker.invalidUrl'));
      return;
    }
    onSelectUrl(safeUrl);
    handleOpenChange(false);
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="flex max-h-[85vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-xl">
        <DialogHeader className="border-b border-border px-5 py-4">
          <DialogTitle>{title ?? t('picker.title')}</DialogTitle>
        </DialogHeader>

        <Tabs
          value={tab}
          onValueChange={(value) =>
            dispatch({
              type: 'tabChanged',
              value: value as MediaPickerSource,
            })
          }
          className="flex min-h-0 flex-1 flex-col gap-0"
        >
          {enabledSources.length > 1 && (
            <div className="border-b border-border px-5 pt-3">
              <TabsList className="mb-3">
                {enabledSources.includes('library') && (
                  <TabsTrigger value="library">
                    <ImageIcon className="h-3.5 w-3.5" />
                    {t('picker.library')}
                  </TabsTrigger>
                )}
                {enabledSources.includes('upload') && (
                  <TabsTrigger value="upload">
                    <UploadSimple className="h-3.5 w-3.5" />
                    {t('picker.upload')}
                  </TabsTrigger>
                )}
                {enabledSources.includes('url') && (
                  <TabsTrigger value="url">
                    <LinkIcon className="h-3.5 w-3.5" />
                    {t('picker.url')}
                  </TabsTrigger>
                )}
              </TabsList>
            </div>
          )}

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4">
            {enabledSources.includes('library') && (
              <TabsContent value="library" className="mt-0 space-y-3">
                <div className="relative">
                  <MagnifyingGlass className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    value={search}
                    onChange={(event) =>
                      dispatch({
                        type: 'searchChanged',
                        value: event.target.value,
                      })
                    }
                    placeholder={t('picker.search')}
                    className="pl-9"
                  />
                </div>

                {isLoading ? (
                  <div className="flex h-48 items-center justify-center text-sm text-muted-foreground">
                    <CircleNotch className="mr-2 h-4 w-4 animate-spin" />
                    {t('picker.loading')}
                  </div>
                ) : assets.length === 0 ? (
                  <div className="flex h-48 flex-col items-center justify-center rounded-[10px] border border-dashed border-border text-center">
                    <ImageIcon className="mb-2 h-6 w-6 text-muted-foreground" />
                    <p className="text-sm font-medium">{t('picker.empty')}</p>
                    <p className="mt-1 text-xs text-muted-foreground">
                      {t('picker.emptyHint')}
                    </p>
                    {enabledSources.includes('upload') && (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="mt-3"
                        onClick={() =>
                          dispatch({ type: 'tabChanged', value: 'upload' })
                        }
                      >
                        {t('picker.uploadImage')}
                      </Button>
                    )}
                  </div>
                ) : (
                  <>
                    <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
                      {assets.map((asset) => {
                        const isSelected = pendingId === asset.id;
                        return (
                          <button
                            key={asset.id}
                            type="button"
                            onClick={() => {
                              if (!isSelected) {
                                dispatch({
                                  type: 'assetSelected',
                                  assetId: asset.id,
                                });
                              }
                            }}
                            onDoubleClick={() => confirmAsset(asset)}
                            className={cn(
                              'group relative aspect-square overflow-hidden rounded-md border bg-muted/30 transition-[border-color,box-shadow]',
                              isSelected
                                ? 'border-violet ring-2 ring-violet/25'
                                : 'border-border hover:border-border-strong',
                            )}
                            title={asset.filename}
                          >
                            {asset.thumbnail?.url || asset.url ? (
                              <img
                                src={asset.thumbnail?.url || asset.url}
                                alt={asset.alt_text || asset.filename}
                                className="h-full w-full object-cover"
                                loading="lazy"
                                decoding="async"
                              />
                            ) : (
                              <div className="flex h-full items-center justify-center">
                                <ImageIcon className="h-5 w-5 text-muted-foreground" />
                              </div>
                            )}
                            {isSelected && (
                              <span className="absolute right-1.5 top-1.5 flex h-5 w-5 items-center justify-center rounded-full bg-violet text-primary-foreground shadow-xs">
                                <Check className="h-3 w-3" />
                              </span>
                            )}
                            <span className="absolute inset-x-0 bottom-0 truncate bg-black/55 px-1.5 py-1 text-xs text-white opacity-0 transition-opacity group-hover:opacity-100">
                              {asset.filename}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                    {hasNextPage && (
                      <Button
                        type="button"
                        variant="outline"
                        className="w-full"
                        disabled={isFetchingNextPage}
                        onClick={() => void fetchNextPage()}
                      >
                        {isFetchingNextPage
                          ? t('picker.loadingMore')
                          : t('picker.loadMore')}
                      </Button>
                    )}
                    {allowVariantSelection &&
                      pendingId &&
                      (() => {
                        const selected = assets.find(
                          (asset) => asset.id === pendingId,
                        );
                        if (
                          !selected ||
                          Object.keys(selected.variants || {}).length === 0
                        ) {
                          return null;
                        }
                        return (
                          <div className="space-y-2 border-t border-border pt-3">
                            <Label htmlFor="media-rendition">
                              {t('picker.rendition')}
                            </Label>
                            <Select
                              value={pendingVariant}
                              onValueChange={(value) =>
                                dispatch({ type: 'variantChanged', value })
                              }
                            >
                              <SelectTrigger id="media-rendition">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectItem value="original">
                                  {t('variants.aspect.original')}
                                </SelectItem>
                                {Object.entries(selected.variants || {})
                                  .sort(([a], [b]) => a.localeCompare(b))
                                  .map(([name, variant]) => (
                                    <SelectItem key={variant.id} value={name}>
                                      {t('picker.variantOption', {
                                        name,
                                        width: variant.width,
                                        height: variant.height,
                                      })}
                                    </SelectItem>
                                  ))}
                              </SelectContent>
                            </Select>
                          </div>
                        );
                      })()}
                  </>
                )}
              </TabsContent>
            )}

            {enabledSources.includes('upload') && (
              <TabsContent value="upload" className="mt-0 space-y-3">
                {uploading || uploadAsset.isPending ? (
                  <div className="flex h-48 flex-col items-center justify-center rounded-[10px] border border-dashed border-border">
                    <CircleNotch className="mb-2 h-5 w-5 animate-spin text-muted-foreground" />
                    <p className="text-sm text-muted-foreground">
                      {t('picker.uploading')}
                    </p>
                  </div>
                ) : (
                  <>
                    <UploadDropzone
                      accept="image/*"
                      onFiles={(files) => void handleUploadFiles(files)}
                      className="py-12"
                    />
                    <p className="text-xs text-muted-foreground">
                      {t('picker.uploadHint')}
                    </p>
                  </>
                )}
              </TabsContent>
            )}

            {enabledSources.includes('url') && onSelectUrl && (
              <TabsContent value="url" className="mt-0 space-y-3">
                <div className="space-y-2">
                  <Label htmlFor="media-picker-url">
                    {t('picker.imageUrl')}
                  </Label>
                  <Input
                    id="media-picker-url"
                    placeholder="https://example.com/image.jpg"
                    value={imageUrl}
                    onChange={(event) =>
                      dispatch({
                        type: 'urlChanged',
                        value: event.target.value,
                      })
                    }
                    onKeyDown={(event) => {
                      if (event.key === 'Enter') {
                        event.preventDefault();
                        handleConfirmUrl();
                      }
                    }}
                  />
                </div>
                <p className="text-xs text-muted-foreground">
                  {t('picker.urlHint')}
                </p>
              </TabsContent>
            )}
          </div>
        </Tabs>

        <DialogFooter className="border-t border-border px-5 py-3">
          <Button variant="outline" onClick={() => handleOpenChange(false)}>
            {t('common:actions.cancel')}
          </Button>
          {tab === 'library' && (
            <Button onClick={handleConfirmLibrary} disabled={!pendingId}>
              {t('picker.title')}
            </Button>
          )}
          {tab === 'url' && (
            <Button onClick={handleConfirmUrl} disabled={!imageUrl.trim()}>
              {t('picker.insertUrl')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
