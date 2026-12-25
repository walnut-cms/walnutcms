import {
  Archive,
  SquaresFour as Boxes,
  ChartBar,
  ClipboardText,
  FileText,
  FlowArrow,
  TreeStructure as FolderTree,
  Globe,
  Image,
  Layout as PanelsTopLeft,
  Plugs as Plug,
  Gear as Settings,
  ShieldCheck,
  Textbox,
  UserGear as UserCog,
  WebhooksLogo,
} from '@phosphor-icons/react';
import type { ComponentType } from 'react';
import { useLocation } from 'react-router';
import { useAuth } from '@/contexts/AuthContext';
import { useContentTypes } from '@/hooks/useContent';
import { useSelectedSite } from '@/hooks/useSites';
import { i18n } from '@/i18n';
import { hasAnyPermission, hasPermission, type User } from '@/lib/api';
import { contentListHref } from '@/lib/contentList';

export type NavigationItem = {
  name: string;
  href: string;
  icon: ComponentType<{ className?: string }>;
  roles?: string[];
  permission?: string;
  /** Show when the user holds any of these permissions. */
  permissions?: string[];
};

/**
 * Where a site-scoped item sits in the sidebar: beside the dashboard, with the
 * content types, or in the collapsible Configuration group.
 */
type SiteNavigationGroup = 'workspace' | 'content' | 'configuration';

type SiteNavigationItem = NavigationItem & { group: SiteNavigationGroup };

export type CollectionNavigationItem = NavigationItem & { typeKey: string };

/** A navigation item whose name reads `common:nav.<key>` when shown. */
function navItem<T extends Omit<NavigationItem, 'name'>>(
  key: string,
  item: T,
): T & { name: string } {
  return {
    ...item,
    get name() {
      return i18n.t(`common:nav.${key}` as 'common:nav.dashboard');
    },
  };
}

const coreNavigation: NavigationItem[] = [
  navItem('dashboard', { href: '/', icon: PanelsTopLeft }),
];

const siteNavigation: SiteNavigationItem[] = [
  navItem('analytics', {
    href: '/analytics',
    icon: ChartBar,
    permission: 'analytics:view',
    group: 'workspace',
  }),
  navItem('contentTypes', {
    href: '/content-types',
    icon: Boxes,
    group: 'configuration',
  }),
  navItem('taxonomies', {
    href: '/taxonomies',
    icon: FolderTree,
    group: 'configuration',
  }),
  navItem('workflows', {
    href: '/workflows',
    icon: FlowArrow,
    group: 'configuration',
  }),
  navItem('webhooks', {
    href: '/webhooks',
    icon: WebhooksLogo,
    permission: 'webhooks:view',
    group: 'configuration',
  }),
  navItem('assets', { href: '/assets', icon: Image, group: 'content' }),
  navItem('forms', { href: '/forms', icon: Textbox, group: 'content' }),
  navItem('archive', { href: '/archive', icon: Archive, group: 'content' }),
  navItem('audit', {
    href: '/audit',
    icon: ClipboardText,
    permissions: ['audit:view_own', 'audit:view_all'],
    group: 'configuration',
  }),
];

const adminNavigation: NavigationItem[] = [
  navItem('users', {
    href: '/users',
    icon: UserCog,
    permission: 'users:view',
  }),
  navItem('roles', {
    href: '/roles',
    icon: ShieldCheck,
    permission: 'users:assign_roles',
  }),
  navItem('sites', {
    href: '/sites',
    icon: Globe,
    roles: ['super_admin', 'admin'],
  }),
  navItem('settings', {
    href: '/settings',
    icon: Settings,
    permission: 'settings:view',
  }),
  navItem('plugins', { href: '/plugins', icon: Plug, roles: ['super_admin'] }),
];

function canSeeNavItem(
  item: NavigationItem,
  subject: Pick<User, 'permissions' | 'role'> | null | undefined,
) {
  if (item.permissions?.length) {
    return hasAnyPermission(subject, ...item.permissions);
  }
  if (item.permission) return hasPermission(subject, item.permission);
  if (item.roles) return item.roles.includes(subject?.role || '');
  return true;
}

/** True when `pathname` is `href` or a page below it. */
function isWithin(pathname: string, href: string) {
  return pathname === href || (href !== '/' && pathname.startsWith(`${href}/`));
}

/**
 * The sidebar's links for the signed-in user and selected site, grouped as
 * they are shown, plus the item for the current page. Site-scoped links use
 * the selected site's permissions; administration uses the user's own.
 *
 * While sites load, every site link is missing. While collections load, only
 * the content types are, and they sit above the links that follow them.
 */
export function useNavigation() {
  const { pathname } = useLocation();
  const { user } = useAuth();
  const { siteId, site, isLoading: sitesLoading } = useSelectedSite();
  const hasSelectedSite = Boolean(site);
  const { data: contentTypes = [], isLoading: collectionsLoading } =
    useContentTypes(hasSelectedSite ? siteId : '');

  const collections: CollectionNavigationItem[] = hasSelectedSite
    ? contentTypes.map((type) => ({
        name: type.name,
        href: contentListHref(type.key),
        icon: FileText,
        typeKey: type.key,
      }))
    : [];
  const siteLinks = hasSelectedSite
    ? siteNavigation.filter((item) => canSeeNavItem(item, site))
    : [];
  const inGroup = (group: SiteNavigationGroup) =>
    siteLinks.filter((item) => item.group === group);

  const workspace = [...coreNavigation, ...inGroup('workspace')];
  const content = [...collections, ...inGroup('content')];
  const configuration = inGroup('configuration');
  const administration = adminNavigation.filter((item) =>
    canSeeNavItem(item, user),
  );
  const pages = [...workspace, ...content, ...configuration, ...administration];
  // The longest match wins, so a nested page never highlights its parent.
  const activePage = pages
    .filter((item) => isWithin(pathname, item.href))
    .sort((a, b) => b.href.length - a.href.length)[0];

  return {
    workspace,
    content,
    configuration,
    administration,
    collections,
    pages,
    activePage,
    sitesLoading,
    collectionsLoading,
  };
}
