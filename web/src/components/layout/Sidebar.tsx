import {
  CaretDown,
  SignOut as LogOut,
  MagnifyingGlass,
  Moon,
  SidebarSimple,
  Sun,
  X,
} from '@phosphor-icons/react';
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useNavigate } from 'react-router';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Button } from '@/components/ui/button';
import { IconSwap } from '@/components/ui/icon-swap';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { UserAvatar } from '@/components/ui/user-avatar';
import { useAuth } from '@/contexts/AuthContext';
import { useTheme } from '@/contexts/ThemeContext';
import { useCompactLayout } from '@/hooks/useCompactLayout';
import { useFlagPreference } from '@/hooks/usePreference';
import { useSelectedSite, useSetSiteStore } from '@/hooks/useSites';
import { useAvailableUpdate } from '@/hooks/useSystemUpdate';
import { sentenceCase } from '@/lib/format';
import { cn } from '@/lib/utils';
import { NavDot } from './NavDot';
import { navGroupLabelClassName, navItemClassName } from './navItem';
import { type NavigationItem, useNavigation } from './navigation';
import { QuickSearch } from './QuickSearch';

export type SidebarProps = {
  instanceName?: string;
  collapsed: boolean;
  mobileOpen: boolean;
  onCollapsedChange: (collapsed: boolean) => void;
  onMobileOpenChange: (open: boolean) => void;
  /** Controls quick search from outside, such as the top bar. */
  searchOpen?: boolean;
  onSearchOpenChange?: (open: boolean) => void;
};

function monogram(name: string) {
  const words = name.trim().split(/\s+/).filter(Boolean);
  const letters =
    words.length > 1 ? `${words[0][0]}${words[1][0]}` : name.slice(0, 2);
  return letters.toUpperCase();
}

/** Stands in for the groups below the workspace links until they are all
 * known, so links never move after they appear. */
function NavigationSkeleton({ collapsed }: { collapsed: boolean }) {
  return (
    <div className="space-y-0.5" aria-hidden>
      {Array.from({ length: 6 }).map((_, index) => (
        <div
          key={index}
          className={cn(
            'flex h-[34px] items-center gap-2.5',
            collapsed ? 'justify-center' : 'px-2.5',
          )}
        >
          <Skeleton className="size-[18px] shrink-0" />
          {!collapsed && <Skeleton className="h-3 w-28" />}
        </div>
      ))}
    </div>
  );
}

export function Sidebar({
  instanceName = 'WalnutCMS',
  collapsed,
  mobileOpen,
  onCollapsedChange,
  onMobileOpenChange,
  searchOpen: controlledSearchOpen,
  onSearchOpenChange,
}: SidebarProps) {
  const { t } = useTranslation();
  const location = useLocation();
  const navigate = useNavigate();
  const { user, logout } = useAuth();
  const { resolvedTheme, setTheme } = useTheme();
  const {
    siteId: selectedSite,
    site: selectedSiteAccess,
    sites,
  } = useSelectedSite();
  const setSiteId = useSetSiteStore();
  const availableUpdate = useAvailableUpdate();
  const {
    workspace,
    content,
    configuration,
    administration,
    collections,
    pages,
    activePage,
    sitesLoading,
    collectionsLoading,
  } = useNavigation();
  const loading = sitesLoading || collectionsLoading;
  const [configOpen, setConfigOpen] = useFlagPreference(
    'cms_config_nav_open',
    true,
  );
  const [adminOpen, setAdminOpen] = useFlagPreference(
    'cms_admin_nav_open',
    true,
  );
  const [ownSearchOpen, setOwnSearchOpen] = useState(false);
  const searchOpen = controlledSearchOpen ?? ownSearchOpen;
  const setSearchOpen = onSearchOpenChange ?? setOwnSearchOpen;
  const [logoutDialogOpen, setLogoutDialogOpen] = useState(false);

  // The drawer only exists below the desktop breakpoint.
  const compact = useCompactLayout();
  useEffect(() => {
    if (!compact && mobileOpen) onMobileOpenChange(false);
  }, [compact, mobileOpen, onMobileOpenChange]);

  const toggleTheme = () =>
    setTheme(resolvedTheme === 'dark' ? 'light' : 'dark');
  const themeButton = (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={t('theme.toggle')}
      onClick={toggleTheme}
    >
      <IconSwap id={resolvedTheme}>
        {resolvedTheme === 'dark' ? (
          <Sun className="text-muted-foreground" />
        ) : (
          <Moon className="text-muted-foreground" />
        )}
      </IconSwap>
    </Button>
  );

  const handleLogout = async () => {
    await logout();
    navigate('/login');
  };

  // Short windows scroll the nav, so keep the current page's item in view once
  // the content types have loaded and the nav has its full length.
  // biome-ignore lint/correctness/useExhaustiveDependencies: reruns when the nav changes
  useEffect(() => {
    document
      .querySelector('nav [aria-current="page"]')
      ?.scrollIntoView?.({ block: 'nearest' });
  }, [location.pathname, loading, collections.length]);

  const renderContent = (isCollapsed: boolean, mobile = false) => {
    const closeMobile = () => {
      if (mobile) onMobileOpenChange(false);
    };

    const renderNavigationItem = (item: NavigationItem) => {
      const isActive = activePage?.href === item.href;
      const notice =
        item.href === '/settings' && availableUpdate
          ? t('nav.updateAvailable')
          : undefined;

      const link = (
        <Link
          to={item.href}
          aria-label={
            isCollapsed
              ? [item.name, notice].filter(Boolean).join(' ')
              : undefined
          }
          aria-current={isActive ? 'page' : undefined}
          onClick={closeMobile}
          className={cn(
            navItemClassName(isActive),
            isCollapsed && 'mx-auto w-[38px] justify-center px-0',
          )}
        >
          <item.icon className="size-[18px] shrink-0" />
          {!isCollapsed && <span className="truncate">{item.name}</span>}
          {notice && (
            <NavDot
              tone="danger"
              label={notice}
              className={isCollapsed ? 'absolute right-1.5 top-1.5' : undefined}
            />
          )}
        </Link>
      );

      if (!isCollapsed || mobile) return <div key={item.href}>{link}</div>;

      return (
        <Tooltip key={item.href}>
          <TooltipTrigger asChild>{link}</TooltipTrigger>
          <TooltipContent side="right">{item.name}</TooltipContent>
        </Tooltip>
      );
    };

    const groupLabel = (label: string) =>
      isCollapsed ? (
        <div className="mx-auto my-1 h-px w-6 bg-border-strong" aria-hidden />
      ) : (
        <div className={cn(navGroupLabelClassName, 'pb-1.5')}>{label}</div>
      );

    return (
      <div className="flex h-full min-h-0 flex-col bg-sidebar text-sidebar-foreground">
        <div
          className={cn(
            'flex shrink-0 items-center',
            isCollapsed
              ? 'h-[104px] flex-col justify-center gap-2 px-2'
              : 'h-16 justify-between pl-5 pr-3',
          )}
        >
          <Link
            to="/"
            onClick={closeMobile}
            aria-label={isCollapsed ? instanceName : undefined}
            className="flex min-w-0 items-center gap-2.5 rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
          >
            <BrandIcon className={isCollapsed ? 'size-6' : 'size-5'} />
            {!isCollapsed && (
              <span className="truncate font-display text-[15px] font-medium tracking-[-0.02em]">
                {instanceName}
              </span>
            )}
          </Link>
          {mobile ? (
            <DialogPrimitive.Close asChild>
              <Button variant="ghost" size="icon" aria-label={t('nav.close')}>
                <X className="size-5 text-muted-foreground" />
              </Button>
            </DialogPrimitive.Close>
          ) : (
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label={isCollapsed ? t('nav.expand') : t('nav.collapse')}
              onClick={() => onCollapsedChange(!isCollapsed)}
            >
              <SidebarSimple
                className={cn(
                  'size-[18px] text-muted-foreground transition-transform',
                  isCollapsed && 'rotate-180',
                )}
              />
            </Button>
          )}
        </div>

        {/* Holds the site switcher's place, so the nav does not move down when
            the sites arrive. */}
        {sitesLoading &&
          (isCollapsed ? (
            <Skeleton className="mx-auto mb-3 size-9 shrink-0 rounded-[10px]" />
          ) : (
            <div className="shrink-0 px-3 pb-4">
              <Skeleton className="h-9 rounded-xl max-sm:h-10" />
            </div>
          ))}
        {isCollapsed && selectedSiteAccess && (
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                className="mx-auto mb-3 flex size-9 items-center justify-center rounded-[10px] bg-brand-soft text-xs font-semibold text-violet shadow-[inset_0_0_0_1px_hsl(var(--brand)/0.18)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
                aria-label={selectedSiteAccess.name}
                onClick={() => onCollapsedChange(false)}
              >
                {monogram(selectedSiteAccess.name)}
              </button>
            </TooltipTrigger>
            <TooltipContent side="right">
              {selectedSiteAccess.name}
            </TooltipContent>
          </Tooltip>
        )}
        {!isCollapsed && sites.length > 0 && (
          <div className="px-3 pb-4">
            <Select value={selectedSite} onValueChange={setSiteId}>
              <SelectTrigger
                aria-label={t('nav.selectSite')}
                className="w-full rounded-xl border-border shadow-card hover:bg-card"
              >
                <span className="flex min-w-0 flex-1 flex-col items-start text-left leading-tight">
                  <span className="w-full truncate text-[13px] font-medium *:truncate">
                    <SelectValue placeholder={t('nav.selectSite')} />
                  </span>
                  {selectedSiteAccess?.domain && (
                    <span className="w-full truncate text-xs text-muted-foreground">
                      {selectedSiteAccess.domain}
                    </span>
                  )}
                </span>
              </SelectTrigger>
              <SelectContent>
                {sites
                  .filter((site) => site.is_active)
                  .map((site) => (
                    <SelectItem key={site.id} value={site.id}>
                      {site.name}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </div>
        )}

        <nav
          className={cn(
            'flex-1 space-y-5 overflow-y-auto overscroll-contain py-1 [scrollbar-gutter:stable]',
            isCollapsed ? 'px-2' : 'px-3',
          )}
        >
          <div className="space-y-0.5">
            {groupLabel(t('nav.groups.workspace'))}
            {mobile && (
              <button
                type="button"
                className={cn(navItemClassName(false), 'w-full')}
                aria-label={t('nav.jump')}
                onClick={() => {
                  closeMobile();
                  setSearchOpen(true);
                }}
              >
                <MagnifyingGlass className="size-[18px] shrink-0" />
                {t('nav.jump')}
              </button>
            )}
            {workspace.map(renderNavigationItem)}
          </div>
          {loading && (
            // A new key once the sites load, because the site's own workspace
            // links then appear above it.
            <NavigationSkeleton
              key={String(sitesLoading)}
              collapsed={isCollapsed}
            />
          )}
          {!loading && content.length > 0 && (
            <div className="space-y-0.5">
              {groupLabel(t('nav.groups.content'))}
              {content.map(renderNavigationItem)}
            </div>
          )}
          {[
            {
              label: t('nav.groups.site'),
              items: configuration,
              expanded: configOpen,
              setExpanded: setConfigOpen,
            },
            {
              label: t('nav.groups.administration'),
              items: administration,
              expanded: adminOpen,
              setExpanded: setAdminOpen,
            },
          ].map(({ label, items, expanded, setExpanded }) => {
            if (loading || !items.length) return null;
            const open = isCollapsed || expanded;
            return (
              <div className="space-y-0.5" key={label}>
                {isCollapsed ? (
                  groupLabel(label)
                ) : (
                  <button
                    type="button"
                    aria-expanded={open}
                    onClick={() => setExpanded(!open)}
                    className={cn(
                      navGroupLabelClassName,
                      'group/label flex w-full items-center justify-between rounded-md pb-1.5 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40',
                    )}
                  >
                    {label}
                    <CaretDown
                      className={cn(
                        'size-3 opacity-0 transition-[opacity,rotate] group-hover/label:opacity-100 group-focus-visible/label:opacity-100',
                        !open && '-rotate-90 opacity-100',
                      )}
                    />
                  </button>
                )}
                {open && items.map(renderNavigationItem)}
              </div>
            );
          })}
        </nav>

        <div className={cn('shrink-0 p-3', isCollapsed && 'px-2')}>
          {isCollapsed ? (
            <div className="flex flex-col items-center gap-1">
              <Tooltip>
                <TooltipTrigger asChild>
                  <Link
                    to="/account/security"
                    aria-label={t('nav.accountSecurity')}
                    className="flex size-9 items-center justify-center rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
                  >
                    <UserAvatar name={user?.name || user?.email} />
                  </Link>
                </TooltipTrigger>
                <TooltipContent side="right">
                  {t('nav.accountSecurity')}
                </TooltipContent>
              </Tooltip>
              {themeButton}
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('nav.logOut')}
                onClick={() => setLogoutDialogOpen(true)}
              >
                <LogOut className="text-muted-foreground" />
              </Button>
            </div>
          ) : (
            <div className="flex items-center gap-1 rounded-xl border border-border bg-card p-1.5 shadow-card dark:bg-surface-raised">
              <Link
                to="/account/security"
                onClick={closeMobile}
                className="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg p-0.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
              >
                <UserAvatar name={user?.name || user?.email} />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium leading-tight">
                    {user?.name || user?.email || t('nav.account')}
                  </p>
                  {user?.role && (
                    <p className="mt-0.5 truncate text-xs text-muted-foreground">
                      {sentenceCase(user.role)}
                    </p>
                  )}
                </div>
              </Link>
              {themeButton}
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('nav.logOut')}
                onClick={() => setLogoutDialogOpen(true)}
              >
                <LogOut className="text-muted-foreground" />
              </Button>
            </div>
          )}
        </div>
      </div>
    );
  };

  return (
    <>
      <aside
        className={cn(
          'fixed inset-y-0 left-0 z-40 hidden bg-sidebar transition-[width] duration-200 ease-in-out lg:block',
          collapsed ? 'w-[72px]' : 'w-[260px]',
        )}
      >
        {renderContent(collapsed)}
      </aside>

      <DialogPrimitive.Root open={mobileOpen} onOpenChange={onMobileOpenChange}>
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-[hsl(var(--overlay)/0.58)] duration-200 ease-out data-[state=closed]:duration-150 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=open]:fade-in-0 data-[state=closed]:fade-out-0 lg:hidden" />
          <DialogPrimitive.Content
            aria-label={t('nav.navigation')}
            className="fixed inset-y-0 left-0 z-50 w-[min(320px,calc(100vw-2rem))] bg-sidebar shadow-overlay outline-none duration-200 ease-out data-[state=closed]:duration-150 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=open]:slide-in-from-left data-[state=closed]:slide-out-to-left lg:hidden"
          >
            <DialogPrimitive.Title className="sr-only">
              {t('nav.navigation')}
            </DialogPrimitive.Title>
            {renderContent(false, true)}
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>

      <QuickSearch
        open={searchOpen}
        onOpenChange={setSearchOpen}
        pages={pages}
        collections={collections}
      />
      <AlertDialog open={logoutDialogOpen} onOpenChange={setLogoutDialogOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('nav.logOutTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('nav.logOutDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={handleLogout}>
              {t('nav.logOut')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
