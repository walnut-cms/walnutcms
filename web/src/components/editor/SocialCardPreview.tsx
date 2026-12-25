import { useTranslation } from 'react-i18next';
import { useSelectedSite } from '@/hooks/useSites';
import { EditorPanelSection } from './EditorPanelSection';

type SocialCardPreviewProps = {
  title: string;
  description?: string;
  imageUrl?: string;
};

/**
 * How a shared link to the entry reads on social sites. It previews the
 * featured image, title, and description the entry already has; there is no
 * separate social override to edit.
 */
export function SocialCardPreview({
  title,
  description,
  imageUrl,
}: SocialCardPreviewProps) {
  const { t } = useTranslation(['content', 'common']);
  const { site } = useSelectedSite();
  const source = site?.domain || site?.name;

  return (
    <EditorPanelSection title={t('seo.socialCard')}>
      <div className="overflow-hidden rounded-lg border border-border">
        {imageUrl && (
          <img
            src={imageUrl}
            alt=""
            className="aspect-[1.91/1] w-full border-b border-border object-cover"
          />
        )}
        <div className="space-y-0.5 px-3 py-2.5">
          {source && (
            <div className="truncate text-xs text-muted-foreground">
              {source}
            </div>
          )}
          <div className="line-clamp-2 text-sm font-medium">
            {title.trim() || t('common:untitled')}
          </div>
          {description?.trim() && (
            <p className="line-clamp-2 text-xs text-muted-foreground">
              {description.trim()}
            </p>
          )}
        </div>
      </div>
      <p className="text-xs text-muted-foreground">{t('seo.socialCardHint')}</p>
    </EditorPanelSection>
  );
}
