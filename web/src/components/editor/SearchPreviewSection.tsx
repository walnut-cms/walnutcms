import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Textarea } from '@/components/ui/textarea';
import { useSelectedSite } from '@/hooks/useSites';
import { cn } from '@/lib/utils';
import { EditorPanelSection } from './EditorPanelSection';

/** Search engines cut descriptions at about this length. */
const DEFAULT_DESCRIPTION_LIMIT = 160;

type SearchPreviewSectionProps = {
  fieldLabel: string;
  description: string;
  /** Shown in the preview when there is no description, such as the excerpt. */
  fallbackDescription?: string;
  title: string;
  slug: string;
  maxLength?: number;
  onDescriptionChange: (value: string) => void;
  disabled: boolean;
  /** An AI assist button for the description, when AI is configured. */
  action?: ReactNode;
  /** The AI panel for the description, when it is open. */
  children?: ReactNode;
};

/**
 * The meta description with a preview of how the entry reads in search
 * results, so the description is written for that context.
 */
export function SearchPreviewSection({
  fieldLabel,
  description,
  fallbackDescription,
  title,
  slug,
  maxLength,
  onDescriptionChange,
  disabled,
  action,
  children,
}: SearchPreviewSectionProps) {
  const { t } = useTranslation(['content', 'common']);
  const { site } = useSelectedSite();
  const limit = maxLength ?? DEFAULT_DESCRIPTION_LIMIT;
  const path = slug.trim() || 'url-slug';
  const previewDescription = description.trim() || fallbackDescription?.trim();

  return (
    <EditorPanelSection title={t('seo.searchPreview')} action={action}>
      <div className="rounded-lg border border-border p-3.5">
        <div className="flex min-w-0 items-center gap-2">
          {site?.logo_url ? (
            <img
              src={site.logo_url}
              alt=""
              className="image-outline size-5 shrink-0 rounded-full object-cover"
            />
          ) : (
            <span
              aria-hidden="true"
              className="grid size-5 shrink-0 place-items-center rounded-full bg-muted text-xs text-muted-foreground"
            >
              {site?.name.charAt(0).toUpperCase()}
            </span>
          )}
          <div className="min-w-0 text-xs">
            <div className="truncate">{site?.name}</div>
            <div className="truncate text-muted-foreground">
              {site?.domain ? `${site.domain} › ${path}` : `/${path}`}
            </div>
          </div>
        </div>
        <div className="mt-2 line-clamp-2 text-base font-medium">
          {title.trim() || t('common:untitled')}
        </div>
        <p className="mt-1 line-clamp-3 text-xs text-muted-foreground">
          {previewDescription || t('seo.addDescription')}
        </p>
      </div>
      {children}
      <div className="relative">
        <Textarea
          aria-label={fieldLabel}
          placeholder={t('seo.descriptionPlaceholder')}
          value={description}
          disabled={disabled}
          onChange={(event) => onDescriptionChange(event.target.value)}
          rows={3}
          className="min-h-24 pb-6"
        />
        <span
          className={cn(
            'absolute right-3 bottom-1.5 text-xs tabular-nums',
            description.length > limit
              ? 'text-destructive'
              : 'text-muted-foreground',
          )}
        >
          {description.length}/{limit}
        </span>
      </div>
    </EditorPanelSection>
  );
}
