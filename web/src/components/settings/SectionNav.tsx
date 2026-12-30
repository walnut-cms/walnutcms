import type { ComponentType, ReactNode } from 'react';
import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { NavDot } from '@/components/layout/NavDot';
import {
  navGroupLabelClassName,
  navItemClassName,
} from '@/components/layout/navItem';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { useSettingsDrafts } from './settingsForm';

/** One entry in a sectioned settings page, such as /settings/:section. */
export interface NavSection {
  /** The URL segment of the section. */
  id: string;
  label: string;
  /** Shown under the section title; omit when the title says enough. */
  description?: string;
  group: string;
  icon: ComponentType<{ className?: string }>;
  /** Draft keys this section edits, so the nav can mark unsaved edits. */
  draftKeys: readonly string[];
}

/** Groups sections in order. Groups follow their first appearance. */
export function groupSections<T extends { group: string }>(
  sections: readonly T[],
) {
  const groups: { name: string; sections: T[] }[] = [];
  for (const section of sections) {
    const group = groups.find((item) => item.name === section.group);
    if (group) {
      group.sections.push(section);
    } else {
      groups.push({ name: section.group, sections: [section] });
    }
  }
  return groups;
}

/**
 * A section list: a grouped vertical nav on wide screens and a section
 * picker on narrow ones. Sections with unsaved edits carry a dot. Render it
 * inside a `SettingsDraftProvider`.
 */
export function SectionNav({
  sections,
  currentId,
  hrefFor,
  label,
  notices = {},
}: {
  sections: readonly NavSection[];
  currentId: string;
  hrefFor: (sectionId: string) => string;
  /** What the sections belong to, such as "Settings". */
  label: string;
  /** Sections that need attention, by ID, with the reason to read out. */
  notices?: Partial<Record<string, string>>;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { drafts } = useSettingsDrafts();
  const groups = groupSections(sections);
  const hasUnsaved = (section: NavSection) =>
    section.draftKeys.some((key) => key in drafts);

  return (
    <>
      <div className="lg:hidden">
        <Select value={currentId} onValueChange={(id) => navigate(hrefFor(id))}>
          <SelectTrigger
            aria-label={t('sectionNav.select', { label })}
            className="w-full"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {groups.map((group) => (
              <SelectGroup key={group.name}>
                <SelectLabel>{group.name}</SelectLabel>
                {group.sections.map((section) => (
                  <SelectItem key={section.id} value={section.id}>
                    {section.label}
                    {hasUnsaved(section) && ` ${t('unsavedSuffix')}`}
                    {notices[section.id] && ` ${notices[section.id]}`}
                  </SelectItem>
                ))}
              </SelectGroup>
            ))}
          </SelectContent>
        </Select>
      </div>

      <nav
        aria-label={t('sectionNav.nav', { label })}
        className="hidden lg:block"
      >
        <div className="sticky top-6 space-y-4">
          {groups.map((group) => (
            <div key={group.name} className="space-y-1">
              <div className={navGroupLabelClassName}>{group.name}</div>
              <div className="space-y-0.5">
                {group.sections.map((section) => {
                  const isActive = section.id === currentId;
                  const notice = notices[section.id];
                  return (
                    <Link
                      key={section.id}
                      to={hrefFor(section.id)}
                      aria-current={isActive ? 'page' : undefined}
                      className={navItemClassName(isActive)}
                    >
                      <section.icon className="size-4 shrink-0" />
                      <span className="truncate">{section.label}</span>
                      {hasUnsaved(section) && (
                        <NavDot tone="warning" label={t('unsavedSuffix')} />
                      )}
                      {notice && <NavDot tone="danger" label={notice} />}
                    </Link>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      </nav>
    </>
  );
}

/**
 * The body of a sectioned settings page: the section nav beside the current
 * section's title, description and content.
 */
export function SectionLayout({
  nav,
  title,
  description,
  children,
}: {
  nav: ReactNode;
  title: string;
  description?: string;
  children: ReactNode;
}) {
  const titleId = useId();
  return (
    <div className="grid gap-6 lg:grid-cols-[12.5rem_minmax(0,1fr)] lg:gap-10">
      {nav}
      <section
        aria-labelledby={titleId}
        className="min-w-0 max-w-4xl space-y-8"
      >
        <div className="space-y-1">
          <h2
            id={titleId}
            className="font-display text-xl font-semibold tracking-[-0.01em]"
          >
            {title}
          </h2>
          {description && (
            <p className="text-sm text-muted-foreground">{description}</p>
          )}
        </div>
        {children}
      </section>
    </div>
  );
}
