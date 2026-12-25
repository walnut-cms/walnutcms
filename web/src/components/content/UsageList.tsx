import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { Badge } from '@/components/ui/badge';
import type { Usage } from '@/lib/api';

export function UsageList({
  usage,
  linked = false,
}: {
  usage: Usage;
  /** Titles open their entry. Leave off where that would lose a question. */
  linked?: boolean;
}) {
  const { t } = useTranslation();
  const more = usage.total - usage.entries.length;
  // A role that may not read content learns only how many there are, which
  // the text beside the list already says.
  if (usage.entries.length === 0) return null;
  return (
    <div className="space-y-2">
      <ul className="max-h-48 divide-y overflow-y-auto overscroll-contain rounded-md border">
        {usage.entries.map((entry) => {
          const title = entry.title || t('untitled');
          return (
            <li
              key={entry.id}
              className="flex items-center gap-2 px-3 py-2 text-sm"
            >
              {linked ? (
                <Link
                  to={`/content/${entry.type_key}/${entry.id}`}
                  className="min-w-0 truncate font-medium hover:underline"
                  title={title}
                >
                  {title}
                </Link>
              ) : (
                <span className="min-w-0 truncate font-medium" title={title}>
                  {title}
                </span>
              )}
              <span className="shrink-0 text-xs text-muted-foreground">
                {entry.type_name}
              </span>
              {entry.is_live && (
                <Badge className="ml-auto">{t('usage.live')}</Badge>
              )}
              {entry.is_archived && (
                <Badge variant="outline" className="ml-auto">
                  {t('usage.archived')}
                </Badge>
              )}
            </li>
          );
        })}
      </ul>
      {more > 0 && (
        <p className="text-xs text-muted-foreground">
          {t('usage.more', { count: more })}
        </p>
      )}
    </div>
  );
}
