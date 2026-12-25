import { Image } from '@phosphor-icons/react';
import { memo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { type Asset } from '@/lib/api';
import { MediaPickerDialog } from './dialogs';

type CoverImageFieldProps = {
  siteId: string;
  label: string;
  selectedAssetId: string;
  selectedAsset?: Asset;
  onChange: (nextValue: string) => void;
  disabled?: boolean;
};

/**
 * An entry's featured image shown as a cover above the title, so the editor
 * previews the article rather than listing it as a form field. Without an
 * image it is a single quiet button. Memoized, so pass a stable `onChange`.
 */
export const CoverImageField = memo(function CoverImageField({
  siteId,
  label,
  selectedAssetId,
  selectedAsset,
  onChange,
  disabled = false,
}: CoverImageFieldProps) {
  const { t } = useTranslation('content');
  const [open, setOpen] = useState(false);
  // The picked asset is shown at once, before the asset query catches up.
  const [localAsset, setLocalAsset] = useState<Asset | undefined>(
    selectedAsset,
  );
  const displayAsset =
    selectedAsset?.id === selectedAssetId
      ? selectedAsset
      : localAsset?.id === selectedAssetId
        ? localAsset
        : undefined;

  const picker = open && (
    <MediaPickerDialog
      open
      onOpenChange={setOpen}
      siteId={siteId}
      title={label}
      sources={['library', 'upload']}
      selectedAssetId={displayAsset?.id}
      onSelectAsset={(asset) => {
        setLocalAsset(asset);
        onChange(asset.id);
      }}
    />
  );

  if (!selectedAssetId) {
    if (disabled) return null;
    return (
      <>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="-ml-2.5 text-muted-foreground hover:text-foreground"
          onClick={() => setOpen(true)}
        >
          <Image />
          {t('cover.add', { field: label.toLocaleLowerCase() })}
        </Button>
        {picker}
      </>
    );
  }

  return (
    <div className="group relative">
      {displayAsset?.url ? (
        <img
          src={displayAsset.url}
          alt={displayAsset.alt_text || displayAsset.filename}
          className="image-outline aspect-[16/7] w-full rounded-xl object-cover sm:aspect-[16/5]"
        />
      ) : (
        <Skeleton className="aspect-[16/7] w-full rounded-xl sm:aspect-[16/5]" />
      )}
      {!disabled && (
        // Shown on hover or keyboard focus; touch screens have no hover, so
        // the buttons stay visible there.
        <div className="absolute right-3 bottom-3 flex gap-1.5 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100">
          <Button
            type="button"
            variant="outline"
            size="xs"
            className="bg-card/90 backdrop-blur-sm"
            onClick={() => setOpen(true)}
          >
            {t('cover.change')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="xs"
            className="bg-card/90 backdrop-blur-sm"
            onClick={() => {
              setLocalAsset(undefined);
              onChange('');
            }}
          >
            {t('cover.remove')}
          </Button>
        </div>
      )}
      {picker}
    </div>
  );
});
