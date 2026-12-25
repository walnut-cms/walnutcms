import {
  ArrowCounterClockwise,
  ArrowsClockwise,
  CaretDown,
  CircleNotch,
  Copy,
  FlipHorizontal,
  FlipVertical,
  MagnifyingGlassMinus,
  MagnifyingGlassPlus,
  Trash,
} from '@phosphor-icons/react';
import {
  useCallback,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  useAsset,
  useDeleteImageVariant,
  usePutImageVariant,
} from '@/hooks/useAssets';
import { i18n } from '@/i18n';
import {
  type Asset,
  type AssetTransform,
  hasActiveRenderJobs,
} from '@/lib/api';
import { planOutput } from '@/lib/imageRendition/plan';
import {
  type CropperTransformData,
  type ImageRotation,
  normalizeCropperTransform,
} from '@/lib/imageTransforms';
import { cn, errorMessage } from '@/lib/utils';
import { ImageCropWorkspace } from './ImageCropWorkspace';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from './ui/alert-dialog';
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
import { Tooltip, TooltipContent, TooltipTrigger } from './ui/tooltip';

type ImageVariantEditorProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  siteId: string;
  asset: Asset;
  onAssetChange: (asset: Asset) => void;
};

type AspectChoice =
  | 'free'
  | 'original'
  | '1:1'
  | '4:3'
  | '3:2'
  | '16:9'
  | '9:16';

const ASPECTS: Array<{ value: AspectChoice; label: string }> = [
  {
    value: 'free',
    get label() {
      return i18n.t('assets:variants.aspect.free');
    },
  },
  {
    value: 'original',
    get label() {
      return i18n.t('assets:variants.aspect.original');
    },
  },
  { value: '1:1', label: '1:1' },
  { value: '4:3', label: '4:3' },
  { value: '3:2', label: '3:2' },
  { value: '16:9', label: '16:9' },
  { value: '9:16', label: '9:16' },
];

const ASPECT_VALUES: Partial<Record<AspectChoice, number>> = {
  '1:1': 1,
  '4:3': 4 / 3,
  '3:2': 3 / 2,
  '16:9': 16 / 9,
  '9:16': 9 / 16,
};

type VariantEditorState = {
  cropperData: CropperTransformData | null;
  zoom: number;
  rotation: ImageRotation;
  flipHorizontal: boolean;
  flipVertical: boolean;
  aspectChoice: AspectChoice;
  outputWidth: string;
  outputHeight: string;
  name: string;
  workspaceKey: number;
};

type VariantEditorAction =
  | { type: 'cropperChanged'; value: CropperTransformData }
  | { type: 'zoomChanged'; value: number }
  | { type: 'rotationChanged'; value: ImageRotation }
  | { type: 'horizontalFlipToggled' }
  | { type: 'verticalFlipToggled' }
  | { type: 'aspectChanged'; value: AspectChoice }
  | { type: 'outputWidthChanged'; value: string }
  | { type: 'outputHeightChanged'; value: string }
  | { type: 'nameChanged'; value: string }
  | { type: 'reset' };

const INITIAL_VARIANT_EDITOR_STATE: VariantEditorState = {
  cropperData: null,
  zoom: 1,
  rotation: 0,
  flipHorizontal: false,
  flipVertical: false,
  aspectChoice: 'free',
  outputWidth: '',
  outputHeight: '',
  name: '',
  workspaceKey: 0,
};

function variantEditorReducer(
  state: VariantEditorState,
  action: VariantEditorAction,
): VariantEditorState {
  switch (action.type) {
    case 'cropperChanged':
      return { ...state, cropperData: action.value };
    case 'zoomChanged':
      return { ...state, zoom: action.value };
    case 'rotationChanged':
      return { ...state, rotation: action.value };
    case 'horizontalFlipToggled':
      return { ...state, flipHorizontal: !state.flipHorizontal };
    case 'verticalFlipToggled':
      return { ...state, flipVertical: !state.flipVertical };
    case 'aspectChanged':
      return { ...state, aspectChoice: action.value };
    case 'outputWidthChanged':
      return { ...state, outputWidth: action.value };
    case 'outputHeightChanged':
      return { ...state, outputHeight: action.value };
    case 'nameChanged':
      return { ...state, name: action.value };
    case 'reset':
      return {
        ...INITIAL_VARIANT_EDITOR_STATE,
        workspaceKey: state.workspaceKey + 1,
      };
  }
}

function blockReason(asset: Asset) {
  switch (asset.transform_block_reason) {
    case 'animated':
      return i18n.t('assets:variants.blocked.animated');
    case 'pixel_limit':
      return i18n.t('assets:variants.blocked.pixelLimit');
    case 'unsupported':
      return i18n.t('assets:variants.blocked.unsupported');
    default:
      return i18n.t('assets:variants.blocked.other');
  }
}

function ControlTooltip({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent side="top" sideOffset={8}>
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

export function ImageVariantEditor({
  open,
  onOpenChange,
  siteId,
  asset,
  onAssetChange,
}: ImageVariantEditorProps) {
  const { t } = useTranslation(['assets', 'common']);
  const [editorState, dispatch] = useReducer(
    variantEditorReducer,
    INITIAL_VARIANT_EDITOR_STATE,
  );
  const [replaceOpen, setReplaceOpen] = useState(false);
  const [deleteName, setDeleteName] = useState<string | null>(null);
  const [variantsExpanded, setVariantsExpanded] = useState(false);
  const {
    cropperData,
    zoom,
    rotation,
    flipHorizontal,
    flipVertical,
    aspectChoice,
    outputWidth,
    outputHeight,
    name,
    workspaceKey,
  } = editorState;

  const putVariant = usePutImageVariant();
  const deleteVariant = useDeleteImageVariant();
  const sourceAspect =
    asset.width && asset.height ? asset.width / asset.height : 4 / 3;
  const originalAspect =
    rotation === 90 || rotation === 270 ? 1 / sourceAspect : sourceAspect;
  const aspectRatio =
    aspectChoice === 'free'
      ? Number.NaN
      : aspectChoice === 'original'
        ? originalAspect
        : ASPECT_VALUES[aspectChoice] || originalAspect;

  const normalizedName = name.trim().toLowerCase();
  const validName =
    normalizedName.length <= 64 &&
    /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(normalizedName);
  const existing = asset.variants?.[normalizedName];
  const requestedWidth = Number(outputWidth);
  const requestedHeight = Number(outputHeight);
  const dimensionsValid =
    (!outputWidth ||
      (Number.isInteger(requestedWidth) &&
        requestedWidth > 0 &&
        requestedWidth <= 8192)) &&
    (!outputHeight ||
      (Number.isInteger(requestedHeight) &&
        requestedHeight > 0 &&
        requestedHeight <= 8192)) &&
    (!outputWidth ||
      !outputHeight ||
      requestedWidth * requestedHeight <= 40_000_000);

  const baseTransform = useMemo<AssetTransform | null>(() => {
    if (!cropperData) return null;
    return normalizeCropperTransform(cropperData, asset.width, asset.height);
  }, [asset.height, asset.width, cropperData]);

  const transform = useMemo<AssetTransform | null>(() => {
    if (!baseTransform) return null;
    const result = { ...baseTransform };
    if (outputWidth) result.width = requestedWidth;
    if (outputHeight) result.height = requestedHeight;
    return result;
  }, [
    baseTransform,
    outputHeight,
    outputWidth,
    requestedHeight,
    requestedWidth,
  ]);

  // The same plan the browser renderer and the server use, so the estimate
  // is the exact output size.
  const estimatedOutput = useMemo(() => {
    if (!asset.width || !asset.height || !dimensionsValid) return null;
    try {
      return planOutput(
        asset.width,
        asset.height,
        transform ?? {
          width: outputWidth ? requestedWidth : undefined,
          height: outputHeight ? requestedHeight : undefined,
        },
      );
    } catch {
      return null;
    }
  }, [
    asset.height,
    asset.width,
    dimensionsValid,
    outputHeight,
    outputWidth,
    requestedHeight,
    requestedWidth,
    transform,
  ]);

  // A variant the browser could not render is finished by the server; follow
  // the asset until those renders complete.
  const [awaitingServer, setAwaitingServer] = useState(false);
  const polling = open && (awaitingServer || hasActiveRenderJobs(asset));
  const liveAsset = useAsset(siteId, asset.id, {
    enabled: polling,
    refetchInterval: polling ? 5000 : false,
  });
  // Only responses fetched after polling began are applied, so a cached copy
  // can never replace a newer asset the editor already holds.
  const pollingSinceRef = useRef(0);
  useEffect(() => {
    if (polling) pollingSinceRef.current = Date.now();
  }, [polling]);
  useEffect(() => {
    const latest = liveAsset.data;
    if (
      !polling ||
      !latest ||
      liveAsset.dataUpdatedAt <= pollingSinceRef.current
    ) {
      return;
    }
    pollingSinceRef.current = liveAsset.dataUpdatedAt;
    onAssetChange(latest);
    if (!hasActiveRenderJobs(latest)) setAwaitingServer(false);
  }, [polling, liveAsset.data, liveAsset.dataUpdatedAt, onAssetChange]);

  const onCropperChange = useCallback((value: CropperTransformData) => {
    dispatch({ type: 'cropperChanged', value });
  }, []);

  const onZoomChange = useCallback((value: number) => {
    dispatch({ type: 'zoomChanged', value });
  }, []);

  const reset = () => {
    dispatch({ type: 'reset' });
    setVariantsExpanded(false);
  };

  const handleOpenChange = (next: boolean) => {
    if (!next) reset();
    onOpenChange(next);
  };

  const save = async () => {
    if (!validName) {
      toast.error(t('variants.invalidName'));
      return;
    }
    if (!transform) {
      toast.error(t('variants.loading'));
      return;
    }
    try {
      const result = await putVariant.mutateAsync({
        siteId,
        asset,
        name: normalizedName,
        transform,
      });
      if (result.status === 'ready') {
        onAssetChange(result.asset);
        toast.success(
          existing ? t('variants.replaced') : t('variants.created'),
        );
      } else {
        setAwaitingServer(true);
        toast.success(t('variants.queued'), {
          description: t('variants.queuedHint'),
        });
      }
      setReplaceOpen(false);
      dispatch({ type: 'nameChanged', value: '' });
    } catch (error) {
      toast.error(errorMessage(error, t('variants.transformFailed')));
    }
  };

  const requestSave = () => {
    if (existing) setReplaceOpen(true);
    else void save();
  };

  const removeVariant = async () => {
    if (!deleteName) return;
    try {
      await deleteVariant.mutateAsync({
        siteId,
        assetId: asset.id,
        name: deleteName,
      });
      // Deleting a name also cancels any server render queued for it.
      const variants = { ...(asset.variants || {}) };
      delete variants[deleteName];
      const renderJobs = { ...(asset.render_jobs || {}) };
      delete renderJobs[deleteName];
      onAssetChange({ ...asset, variants, render_jobs: renderJobs });
      toast.success(t('variants.deleted'));
    } catch (error) {
      toast.error(errorMessage(error, t('variants.deleteFailed')));
    } finally {
      setDeleteName(null);
    }
  };

  const variantEntries = Object.entries(asset.variants || {}).sort(([a], [b]) =>
    a.localeCompare(b),
  );
  const renderJobEntries = Object.entries(asset.render_jobs || {}).sort(
    ([a], [b]) => a.localeCompare(b),
  );

  return (
    <>
      <Dialog open={open} onOpenChange={handleOpenChange}>
        <DialogContent className="flex max-h-[92vh] flex-col gap-0 overflow-y-auto p-0 data-[state=open]:zoom-in-100 data-[state=closed]:zoom-out-100 sm:max-w-6xl lg:h-[min(92vh,820px)] lg:overflow-hidden">
          <DialogHeader className="border-b border-border px-5 py-4 pr-14 sm:px-6 sm:pr-16">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0">
                <DialogTitle>{t('variants.title')}</DialogTitle>
                <p className="mt-1 truncate text-sm text-muted-foreground">
                  {asset.filename}
                  {asset.width && asset.height
                    ? ` · ${t('variants.dimensions', { width: asset.width, height: asset.height })}`
                    : ''}
                </p>
              </div>
              {asset.transformable !== false && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={reset}
                  disabled={putVariant.isPending}
                  className="shrink-0"
                >
                  <ArrowCounterClockwise />
                  {t('variants.reset')}
                </Button>
              )}
            </div>
          </DialogHeader>

          {asset.transformable === false ? (
            <div className="flex flex-1 flex-col">
              <div className="flex flex-1 flex-col items-center justify-center px-6 py-16 text-center">
                <p className="text-sm font-medium">
                  {t('variants.unavailable')}
                </p>
                <p className="mt-2 max-w-md text-sm text-muted-foreground">
                  {blockReason(asset)}
                </p>
              </div>
              <DialogFooter className="border-t border-border px-5 py-3 sm:px-6">
                <Button
                  variant="outline"
                  onClick={() => handleOpenChange(false)}
                >
                  {t('common:actions.cancel')}
                </Button>
              </DialogFooter>
            </div>
          ) : (
            <div className="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,1fr)_340px]">
              <div className="flex min-h-[390px] min-w-0 flex-col bg-zinc-950 lg:min-h-0">
                <div className="min-h-0 flex-1 p-3 sm:p-5">
                  <ImageCropWorkspace
                    key={`${asset.id}-${workspaceKey}`}
                    src={asset.url}
                    alt={asset.alt_text || asset.filename}
                    aspectRatio={aspectRatio}
                    rotation={rotation}
                    flipHorizontal={flipHorizontal}
                    flipVertical={flipVertical}
                    zoom={zoom}
                    onZoomChange={onZoomChange}
                    onTransformChange={onCropperChange}
                  />
                </div>

                <div className="flex flex-col gap-3 border-t border-white/10 bg-zinc-950 px-4 py-3 text-zinc-100 sm:flex-row sm:items-center sm:px-5">
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <MagnifyingGlassMinus
                      className="size-4 shrink-0 text-zinc-400"
                      aria-hidden="true"
                    />
                    <Label htmlFor="image-zoom" className="sr-only">
                      {t('variants.zoom')}
                    </Label>
                    <input
                      id="image-zoom"
                      type="range"
                      min="1"
                      max="3"
                      step="0.01"
                      value={zoom}
                      onChange={(event) =>
                        dispatch({
                          type: 'zoomChanged',
                          value: Number(event.target.value),
                        })
                      }
                      className="h-2 min-w-24 flex-1 cursor-pointer accent-violet"
                    />
                    <MagnifyingGlassPlus
                      className="size-4 shrink-0 text-zinc-400"
                      aria-hidden="true"
                    />
                    <span className="w-10 text-right text-xs tabular-nums text-zinc-400">
                      {Math.round(zoom * 100)}%
                    </span>
                  </div>

                  <div className="flex items-center gap-2">
                    <ControlTooltip label={t('variants.rotateTooltip')}>
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="outline"
                        aria-label={t('variants.rotate')}
                        onClick={() =>
                          dispatch({
                            type: 'rotationChanged',
                            value: ((rotation + 90) % 360) as ImageRotation,
                          })
                        }
                        className="border-white/15 bg-white/5 text-zinc-100 hover:border-white/25 hover:bg-white/10 hover:text-white dark:bg-white/5 dark:hover:bg-white/10"
                      >
                        <ArrowsClockwise />
                      </Button>
                    </ControlTooltip>
                    <ControlTooltip label={t('variants.flipHorizontalTooltip')}>
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="outline"
                        aria-label={t('variants.flipHorizontal')}
                        aria-pressed={flipHorizontal}
                        onClick={() =>
                          dispatch({ type: 'horizontalFlipToggled' })
                        }
                        className={cn(
                          'border-white/15 bg-white/5 text-zinc-100 hover:border-white/25 hover:bg-white/10 hover:text-white dark:bg-white/5 dark:hover:bg-white/10',
                          flipHorizontal &&
                            'border-violet/70 bg-violet/20 text-white dark:bg-violet/20',
                        )}
                      >
                        <FlipHorizontal />
                      </Button>
                    </ControlTooltip>
                    <ControlTooltip label={t('variants.flipVerticalTooltip')}>
                      <Button
                        type="button"
                        size="icon-sm"
                        variant="outline"
                        aria-label={t('variants.flipVertical')}
                        aria-pressed={flipVertical}
                        onClick={() =>
                          dispatch({ type: 'verticalFlipToggled' })
                        }
                        className={cn(
                          'border-white/15 bg-white/5 text-zinc-100 hover:border-white/25 hover:bg-white/10 hover:text-white dark:bg-white/5 dark:hover:bg-white/10',
                          flipVertical &&
                            'border-violet/70 bg-violet/20 text-white dark:bg-violet/20',
                        )}
                      >
                        <FlipVertical />
                      </Button>
                    </ControlTooltip>
                  </div>
                </div>
              </div>

              <div className="flex min-h-0 flex-col border-t border-border bg-popover lg:border-l lg:border-t-0">
                <div className="min-h-0 flex-1 space-y-6 px-5 py-5 lg:overflow-y-auto lg:overscroll-contain">
                  <section className="space-y-3">
                    <div>
                      <Label>{t('variants.cropRatio')}</Label>
                      <p className="mt-1 text-xs text-muted-foreground">
                        {t('variants.cropHint')}
                      </p>
                    </div>
                    <div
                      role="radiogroup"
                      aria-label={t('variants.cropRatio')}
                      className="grid grid-cols-4 gap-1 rounded-lg border border-border bg-muted/60 p-1"
                    >
                      {ASPECTS.map((choice) => {
                        const active = aspectChoice === choice.value;
                        return (
                          <Button
                            key={choice.value}
                            type="button"
                            role="radio"
                            aria-checked={active}
                            size="sm"
                            variant="ghost"
                            onClick={() =>
                              dispatch({
                                type: 'aspectChanged',
                                value: choice.value,
                              })
                            }
                            className={cn(
                              'h-8 min-w-0 px-2 text-muted-foreground shadow-none hover:bg-card/70',
                              active &&
                                'border-border bg-card text-violet hover:bg-card',
                            )}
                          >
                            {choice.label}
                          </Button>
                        );
                      })}
                    </div>
                  </section>

                  <section className="space-y-3 border-t border-border pt-5">
                    <div>
                      <Label>{t('variants.bounds')}</Label>
                      <p className="mt-1 text-xs text-muted-foreground">
                        {t('variants.boundsHint')}
                      </p>
                    </div>
                    <div className="grid grid-cols-2 gap-2">
                      <div className="space-y-1.5">
                        <Label
                          htmlFor="variant-output-width"
                          className="text-xs font-normal text-muted-foreground"
                        >
                          {t('variants.maxWidth')}
                        </Label>
                        <Input
                          id="variant-output-width"
                          type="number"
                          min={1}
                          max={8192}
                          placeholder={t('variants.width')}
                          value={outputWidth}
                          onChange={(event) =>
                            dispatch({
                              type: 'outputWidthChanged',
                              value: event.target.value,
                            })
                          }
                        />
                      </div>
                      <div className="space-y-1.5">
                        <Label
                          htmlFor="variant-output-height"
                          className="text-xs font-normal text-muted-foreground"
                        >
                          {t('variants.maxHeight')}
                        </Label>
                        <Input
                          id="variant-output-height"
                          type="number"
                          min={1}
                          max={8192}
                          placeholder={t('variants.height')}
                          value={outputHeight}
                          onChange={(event) =>
                            dispatch({
                              type: 'outputHeightChanged',
                              value: event.target.value,
                            })
                          }
                        />
                      </div>
                    </div>
                    {!dimensionsValid && (
                      <p className="text-xs text-destructive">
                        {t('variants.boundsInvalid')}
                      </p>
                    )}
                    {estimatedOutput && dimensionsValid && (
                      <div className="flex items-center justify-between rounded-lg bg-muted/55 px-3 py-2 text-xs">
                        <span className="text-muted-foreground">
                          {t('variants.estimated')}
                        </span>
                        <span className="font-medium tabular-nums">
                          {t('variants.dimensions', {
                            width: estimatedOutput.width,
                            height: estimatedOutput.height,
                          })}
                        </span>
                      </div>
                    )}
                  </section>

                  <section className="space-y-3 border-t border-border pt-5">
                    <div className="space-y-2">
                      <Label htmlFor="variant-name">{t('variants.name')}</Label>
                      <Input
                        id="variant-name"
                        placeholder="hero-16x9"
                        value={name}
                        maxLength={64}
                        aria-invalid={name.length > 0 && !validName}
                        onChange={(event) =>
                          dispatch({
                            type: 'nameChanged',
                            value: event.target.value.toLowerCase(),
                          })
                        }
                      />
                      {name.length > 0 && !validName && (
                        <p className="text-xs text-destructive">
                          {t('variants.invalidNameHint')}
                        </p>
                      )}
                    </div>
                    <div className="flex items-center justify-between text-sm">
                      <span className="text-muted-foreground">
                        {t('variants.format')}
                      </span>
                      <span className="font-medium">{asset.mime_type}</span>
                    </div>
                  </section>

                  {renderJobEntries.length > 0 && (
                    <section className="space-y-1 border-t border-border pt-4">
                      <Label>{t('variants.rendering')}</Label>
                      {renderJobEntries.map(([jobName, job]) => (
                        <div
                          key={jobName}
                          className="flex items-center gap-2 px-2 py-1.5 text-sm"
                        >
                          {job.status === 'pending' || job.retrying ? (
                            <CircleNotch className="size-4 shrink-0 animate-spin text-muted-foreground" />
                          ) : null}
                          <span className="min-w-0 flex-1 truncate font-medium">
                            {jobName}
                          </span>
                          <span
                            className={cn(
                              'text-xs text-muted-foreground',
                              job.status === 'failed' &&
                                !job.retrying &&
                                'text-destructive',
                            )}
                          >
                            {job.status === 'pending'
                              ? t('variants.job.queued')
                              : job.retrying
                                ? t('variants.job.retrying')
                                : t('variants.job.failed')}
                          </span>
                        </div>
                      ))}
                    </section>
                  )}

                  {variantEntries.length > 0 && (
                    <section className="border-t border-border pt-4">
                      <Button
                        type="button"
                        variant="ghost"
                        aria-expanded={variantsExpanded}
                        onClick={() => setVariantsExpanded((value) => !value)}
                        className="h-9 w-full justify-between px-2"
                      >
                        <span>
                          {t('variants.existing')}
                          <span className="ml-2 text-xs font-normal text-muted-foreground">
                            {variantEntries.length}
                          </span>
                        </span>
                        <CaretDown
                          className={cn(
                            'transition-transform',
                            variantsExpanded && 'rotate-180',
                          )}
                        />
                      </Button>
                      {variantsExpanded && (
                        <div className="mt-2 space-y-1">
                          {variantEntries.map(([variantName, variant]) => (
                            <div
                              key={variant.id}
                              className="flex items-center gap-2 rounded-lg px-2 py-2 text-sm hover:bg-muted/50"
                            >
                              <div className="min-w-0 flex-1">
                                <p className="truncate font-medium">
                                  {variantName}
                                </p>
                                <p className="text-xs text-muted-foreground">
                                  {variant.width} × {variant.height}
                                </p>
                              </div>
                              <ControlTooltip label={t('variants.copyUrl')}>
                                <Button
                                  type="button"
                                  size="icon-sm"
                                  variant="ghost"
                                  aria-label={t('variants.copyNamedUrl', {
                                    name: variantName,
                                  })}
                                  onClick={() => {
                                    void navigator.clipboard.writeText(
                                      variant.url,
                                    );
                                    toast.success(t('variants.urlCopied'));
                                  }}
                                >
                                  <Copy />
                                </Button>
                              </ControlTooltip>
                              <ControlTooltip label={t('variants.delete')}>
                                <Button
                                  type="button"
                                  size="icon-sm"
                                  variant="ghost"
                                  aria-label={t('variants.deleteNamed', {
                                    name: variantName,
                                  })}
                                  onClick={() => setDeleteName(variantName)}
                                >
                                  <Trash className="text-destructive" />
                                </Button>
                              </ControlTooltip>
                            </div>
                          ))}
                        </div>
                      )}
                    </section>
                  )}
                </div>

                <DialogFooter className="sticky bottom-0 border-t border-border bg-popover px-5 py-4">
                  <Button
                    variant="outline"
                    onClick={() => handleOpenChange(false)}
                  >
                    {t('common:actions.cancel')}
                  </Button>
                  <Button
                    onClick={requestSave}
                    disabled={
                      !validName ||
                      !dimensionsValid ||
                      !transform ||
                      putVariant.isPending
                    }
                  >
                    {putVariant.isPending && (
                      <CircleNotch className="animate-spin" />
                    )}
                    {t('variants.create')}
                  </Button>
                </DialogFooter>
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>

      <AlertDialog open={replaceOpen} onOpenChange={setReplaceOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('variants.replaceTitle', { name: normalizedName })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('variants.replaceDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void save()}>
              {t('variants.replace')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={Boolean(deleteName)}
        onOpenChange={(next) => !next && setDeleteName(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('variants.deleteTitle', { name: deleteName })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('variants.deleteDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => void removeVariant()}
            >
              {t('variants.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
