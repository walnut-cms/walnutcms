import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import {
  OPTION_LIMIT,
  OptionPopover,
  OptionSearch,
  useOptionSearch,
} from '@/components/ui/option-search';
import { SwitchField } from '@/components/ui/switch-field';
import { useAuthors } from '@/hooks/useAuthors';
import type { VersionDetailChanges } from '@/hooks/useContentEditorDraft';
import type { AuthorOption } from '@/lib/api';
import { DateTimePicker } from './DateTimePicker';
import { EditorPanelSection } from './EditorPanelSection';

type BylineSectionProps = {
  siteId: string;
  author: AuthorOption | null;
  showAuthor: boolean;
  /** Public date set by hand, or '' to use the first publish. */
  publishedAt: string;
  /** Whether readers can see authors of this content type at all. */
  bylinesEnabled: boolean;
  disabled: boolean;
  onChange: (changes: VersionDetailChanges) => void;
};

export function BylineSection({
  siteId,
  author,
  showAuthor,
  publishedAt,
  bylinesEnabled,
  disabled,
  onChange,
}: BylineSectionProps) {
  const { t } = useTranslation('content');
  return (
    <EditorPanelSection collapsible title={t('byline.title')}>
      <Field
        id="entry-author"
        label={t('byline.author')}
        hint={bylinesEnabled ? undefined : t('byline.internalHint')}
      >
        <OptionPopover
          id="entry-author"
          label={t('byline.author')}
          value={author?.name || t('byline.noAuthor')}
          disabled={disabled}
          describedBy={fieldDescribedBy('entry-author', !bylinesEnabled)}
        >
          {(close) => (
            <AuthorOptions
              siteId={siteId}
              selected={author}
              onSelect={(next) => {
                onChange({ author: next });
                close();
              }}
            />
          )}
        </OptionPopover>
      </Field>
      {bylinesEnabled && author && (
        <SwitchField
          id="entry-show-author"
          label={t('byline.show')}
          hint={t('byline.showHint')}
          checked={showAuthor}
          disabled={disabled}
          onCheckedChange={(checked) => onChange({ showAuthor: checked })}
        />
      )}
      <Field
        id="entry-published-at"
        label={t('byline.publishedDate')}
        hint={t('byline.publishedDateHint')}
      >
        <DateTimePicker
          id="entry-published-at"
          value={publishedAt}
          onChange={(value) => onChange({ publishedAt: value })}
          disabled={disabled}
          placeholder={t('byline.automatic')}
          describedBy={fieldDescribedBy('entry-published-at', true)}
          latest={new Date()}
        />
        {publishedAt && !disabled && (
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 w-fit text-muted-foreground"
            onClick={() => onChange({ publishedAt: '' })}
          >
            {t('byline.useAutomatic')}
          </Button>
        )}
      </Field>
    </EditorPanelSection>
  );
}

function AuthorOptions({
  siteId,
  selected,
  onSelect,
}: {
  siteId: string;
  selected: AuthorOption | null;
  onSelect: (author: AuthorOption | null) => void;
}) {
  const { t } = useTranslation('content');
  const search = useOptionSearch();
  const { data, isSuccess, isError, isPlaceholderData } = useAuthors(siteId, {
    search: search.query,
    limit: OPTION_LIMIT,
  });
  return (
    <OptionSearch
      search={search}
      result={{
        options: data?.items ?? [],
        hasMore: data?.hasMore,
        isSuccess,
        isError,
        isPlaceholderData,
      }}
      searchPlaceholder={t('byline.searchAuthors')}
      selectedIds={selected ? [selected.id] : []}
      clearLabel={t('byline.noAuthor')}
      onSelect={onSelect}
    />
  );
}
