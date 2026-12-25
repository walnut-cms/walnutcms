import { List, MagnifyingGlass } from '@phosphor-icons/react';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useMatch } from 'react-router';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Button } from '@/components/ui/button';
import { useDocumentTitle } from '@/hooks/useDocumentTitle';
import { useFlagPreference } from '@/hooks/usePreference';
import { usePublicSettings } from '@/hooks/usePublicSettings';
import { cn } from '@/lib/utils';
import { useNavigation } from './navigation';
import { PausedServerNotice } from './PausedServerNotice';
import { QuickSearchButton, QuickSearchContext } from './QuickSearch';
import { Sidebar } from './Sidebar';

export function Layout() {
  // The editor keeps its own sidebar choice, collapsed by default to give the
  // writing area room, so expanding it there does not change other pages.
  const [pageCollapsed, setPageCollapsed] = useFlagPreference(
    'cms_sidebar_collapsed',
    false,
  );
  const [editorCollapsed, setEditorCollapsed] = useFlagPreference(
    'cms_editor_sidebar_collapsed',
    true,
  );
  const isEditorRoute = Boolean(useMatch('/content/:typeKey/:entryId'));
  const sidebarCollapsed = isEditorRoute ? editorCollapsed : pageCollapsed;
  const setSidebarCollapsed = isEditorRoute
    ? setEditorCollapsed
    : setPageCollapsed;
  const { t } = useTranslation();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const openSearch = useCallback(() => setSearchOpen(true), []);
  const { data: instanceSettings } = usePublicSettings();
  const instanceName = instanceSettings?.site_name?.trim() || 'WalnutCMS';
  const { activePage } = useNavigation();
  useDocumentTitle(
    activePage ? `${activePage.name} · ${instanceName}` : instanceName,
  );

  return (
    <div className="min-h-screen bg-sidebar">
      <Sidebar
        instanceName={instanceName}
        collapsed={sidebarCollapsed}
        mobileOpen={mobileOpen}
        onCollapsedChange={setSidebarCollapsed}
        onMobileOpenChange={setMobileOpen}
        searchOpen={searchOpen}
        onSearchOpenChange={setSearchOpen}
      />
      {!isEditorRoute && (
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between border-b border-border bg-sidebar/95 px-4 backdrop-blur-sm lg:hidden">
          <Button
            variant="ghost"
            size="icon"
            aria-label={t('nav.open')}
            onClick={() => setMobileOpen(true)}
          >
            <List className="size-5" />
          </Button>
          <Link to="/" className="flex min-w-0 items-center gap-2">
            <BrandIcon className="size-5" />
            <span className="truncate font-display text-[15px] font-medium tracking-[-0.02em]">
              {instanceName}
            </span>
          </Link>
          <Button
            variant="ghost"
            size="icon"
            aria-label={t('nav.jump')}
            onClick={openSearch}
          >
            <MagnifyingGlass className="size-5" />
          </Button>
        </header>
      )}
      <main
        className={cn(
          'min-h-[calc(100vh-3.5rem)] bg-background transition-[margin] duration-200 ease-in-out lg:min-h-screen lg:bg-sidebar lg:p-2',
          sidebarCollapsed ? 'lg:ml-[72px]' : 'lg:ml-[260px]',
        )}
      >
        {/* overflow-clip keeps a full-bleed page inside the rounded corners
            without becoming a scroll container, so sticky bars still stick
            to the viewport. */}
        <div className="min-h-[calc(100vh-3.5rem)] bg-background lg:min-h-[calc(100vh-1rem)] lg:overflow-clip lg:rounded-xl lg:border lg:border-border">
          <QuickSearchContext.Provider value={openSearch}>
            <Outlet />
          </QuickSearchContext.Provider>
        </div>
      </main>
    </div>
  );
}

/**
 * The padded, width-capped column most pages sit in. A page that needs the
 * whole workspace panel, such as the content editor, is routed outside it.
 */
export function PageContainer() {
  return (
    <div className="mx-auto w-full max-w-[1440px] p-4 sm:p-6 lg:p-8 lg:pt-5">
      <div className="mb-5 hidden justify-end lg:flex">
        <QuickSearchButton />
      </div>
      <PausedServerNotice />
      <Outlet />
    </div>
  );
}
