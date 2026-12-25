import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  Children,
  type ComponentType,
  isValidElement,
  lazy,
  type ReactNode,
  Suspense,
  useEffect,
} from 'react';
import {
  BrowserRouter,
  createRoutesFromElements,
  matchRoutes,
  Navigate,
  Route,
  useLocation,
  useRoutes,
  useSearchParams,
} from 'react-router';
import { i18n, type Namespace } from '@/i18n';
import { PasswordChangeGate } from './components/account/PasswordChangeGate';
import { Layout, PageContainer } from './components/layout/Layout';
import { FullScreenLoader } from './components/ui/full-screen-loader';
import { Toaster } from './components/ui/sonner';
import { TooltipProvider } from './components/ui/tooltip';
import {
  AuthProvider,
  needsTwoFactorSetup,
  useAuth,
} from './contexts/AuthContext';
import { ThemeProvider } from './contexts/ThemeContext';
import { safeReturnPath } from './lib/utils';

/**
 * Lazy-loads a page module's named export of the same name, together with the
 * text catalogs the page shows, so neither waits for the other.
 */
function lazyPage<K extends string>(
  load: () => Promise<Record<K, ComponentType>>,
  name: K,
  ...catalogs: Namespace[]
) {
  const preload = async () => {
    const [module] = await Promise.all([load(), i18n.loadNamespaces(catalogs)]);
    return { default: module[name] };
  };
  return Object.assign(lazy(preload), { preload });
}

const Analytics = lazyPage(
  () => import('./pages/Analytics'),
  'Analytics',
  'dashboard',
);
const Archive = lazyPage(() => import('./pages/Archive'), 'Archive', 'content');
const Assets = lazyPage(() => import('./pages/Assets'), 'Assets', 'assets');
const AuditLog = lazyPage(
  () => import('./pages/AuditLog'),
  'AuditLog',
  'audit',
);
const ChangePassword = lazyPage(
  () => import('./pages/ChangePassword'),
  'ChangePassword',
  'account',
);
const AccountSecurity = lazyPage(
  () => import('./pages/AccountSecurity'),
  'AccountSecurity',
  'account',
);
const ConnectApp = lazyPage(
  () => import('./pages/ConnectApp'),
  'ConnectApp',
  'account',
);
const ContentEditor = lazyPage(
  () => import('./pages/ContentEditor'),
  'ContentEditor',
  'content',
  'ai',
  'assets',
);
const ContentList = lazyPage(
  () => import('./pages/ContentList'),
  'ContentList',
  'content',
);
const ContentTypes = lazyPage(
  () => import('./pages/ContentTypes'),
  'ContentTypes',
  'contentTypes',
);
const ContentTypeEditor = lazyPage(
  () => import('./pages/ContentTypeEditor'),
  'ContentTypeEditor',
  'contentTypes',
);
const Dashboard = lazyPage(
  () => import('./pages/Dashboard'),
  'Dashboard',
  'dashboard',
  'audit',
);
const FormEditor = lazyPage(
  () => import('./pages/FormEditor'),
  'FormEditor',
  'forms',
);
const Forms = lazyPage(() => import('./pages/Forms'), 'Forms', 'forms');
const FormResponses = lazyPage(
  () => import('./pages/FormResponses'),
  'FormResponses',
  'forms',
);
const Login = lazyPage(() => import('./pages/Login'), 'Login');
const Setup = lazyPage(() => import('./pages/Setup'), 'Setup', 'account');
const NewSite = lazyPage(() => import('./pages/NewSite'), 'NewSite', 'sites');
const Plugins = lazyPage(() => import('./pages/Plugins'), 'Plugins', 'plugins');
const ResetPassword = lazyPage(
  () => import('./pages/ResetPassword'),
  'ResetPassword',
  'account',
);
const Roles = lazyPage(() => import('./pages/Roles'), 'Roles', 'users');
const Settings = lazyPage(
  () => import('./pages/Settings'),
  'Settings',
  'settings',
  'account',
);
const SiteSettings = lazyPage(
  () => import('./pages/SiteSettings'),
  'SiteSettings',
  'sites',
);
const Sites = lazyPage(() => import('./pages/Sites'), 'Sites', 'sites');
const TwoFactorSetup = lazyPage(
  () => import('./pages/TwoFactorSetup'),
  'TwoFactorSetup',
  'account',
);
const Taxonomies = lazyPage(
  () => import('./pages/Taxonomies'),
  'Taxonomies',
  'taxonomies',
);
const Users = lazyPage(() => import('./pages/Users'), 'Users', 'users');
const VerifyEmail = lazyPage(
  () => import('./pages/VerifyEmail'),
  'VerifyEmail',
);
const VerifyPasswordChange = lazyPage(
  () => import('./pages/VerifyPasswordChange'),
  'VerifyPasswordChange',
);
const Workflows = lazyPage(
  () => import('./pages/Workflows'),
  'Workflows',
  'workflows',
);
const Webhooks = lazyPage(
  () => import('./pages/Webhooks'),
  'Webhooks',
  'webhooks',
);
const WebhookEditor = lazyPage(
  () => import('./pages/WebhookEditor'),
  'WebhookEditor',
  'webhooks',
);

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 1000 * 60,
      retry: 1,
    },
  },
});

/**
 * Guards authenticated routes. An account that must change its password, or
 * must enroll two-factor authentication, sees only the screen for that step,
 * in the same order the API enforces them.
 */
function AuthWrapper({
  children,
  allowPasswordChange = false,
  allowTwoFactorSetup = false,
}: {
  children: ReactNode;
  allowPasswordChange?: boolean;
  allowTwoFactorSetup?: boolean;
}) {
  const { isAuthenticated, isLoading, user } = useAuth();
  const location = useLocation();

  if (isLoading) {
    return <FullScreenLoader label={i18n.t('common:loading')} />;
  }

  if (!isAuthenticated) {
    // Come back to the page after signing in, such as an AI app's consent
    // screen.
    const target = `${location.pathname}${location.search}`;
    return (
      <Navigate
        to={
          target === '/'
            ? '/login'
            : `/login?next=${encodeURIComponent(target)}`
        }
        replace
      />
    );
  }

  if (user?.must_change_password && !allowPasswordChange) {
    return <Navigate to="/change-password" replace />;
  }

  if (!user?.must_change_password && allowPasswordChange) {
    return <Navigate to="/" replace />;
  }

  if (allowPasswordChange) {
    return <>{children}</>;
  }

  // The setup screen decides itself when to leave: confirming enrollment
  // makes the account enrolled while the recovery codes are still on screen.
  if (needsTwoFactorSetup(user) && !allowTwoFactorSetup) {
    return <Navigate to="/two-factor-setup" replace />;
  }

  return <>{children}</>;
}

/** Downloads the page that follows signing in while the form is filled in. */
function PreloadNextPage({ children }: { children: ReactNode }) {
  const [searchParams] = useSearchParams();
  const path = safeReturnPath(searchParams.get('next'));
  useEffect(() => preloadRoute(path), [path]);
  return <>{children}</>;
}

const routes = createRoutesFromElements(
  <>
    <Route path="/verify-password-change" element={<VerifyPasswordChange />} />
    <Route path="/setup" element={<Setup />} />
    <Route
      path="/login"
      element={
        <PreloadNextPage>
          <Login />
        </PreloadNextPage>
      }
    />
    <Route path="/verify-email" element={<VerifyEmail />} />
    <Route path="/reset-password" element={<ResetPassword />} />
    <Route
      path="/change-password"
      element={
        <AuthWrapper allowPasswordChange>
          <ChangePassword />
        </AuthWrapper>
      }
    />
    <Route
      path="/connect/:id"
      element={
        <AuthWrapper>
          <ConnectApp />
        </AuthWrapper>
      }
    />
    <Route
      path="/two-factor-setup"
      element={
        <AuthWrapper allowTwoFactorSetup>
          <TwoFactorSetup />
        </AuthWrapper>
      }
    />
    <Route
      path="/"
      element={
        <AuthWrapper>
          <Layout />
        </AuthWrapper>
      }
    >
      {/* The editor fills the workspace panel edge to edge. */}
      <Route path="content/:typeKey/new" element={<ContentEditor />} />
      <Route path="content/:typeKey/:entryId" element={<ContentEditor />} />
      <Route element={<PageContainer />}>
        <Route index element={<Dashboard />} />
        <Route path="account/security" element={<AccountSecurity />} />
        <Route path="content-types" element={<ContentTypes />} />
        <Route path="content-types/new" element={<ContentTypeEditor />} />
        <Route path="content-types/:typeKey" element={<ContentTypeEditor />} />
        <Route path="content/:typeKey" element={<ContentList />} />
        <Route path="taxonomies" element={<Taxonomies />} />
        <Route path="workflows" element={<Workflows />} />
        <Route path="webhooks" element={<Webhooks />} />
        <Route path="webhooks/new" element={<WebhookEditor />} />
        <Route path="webhooks/:webhookId" element={<WebhookEditor />} />
        <Route path="assets" element={<Assets />} />
        <Route path="forms" element={<Forms />} />
        <Route path="forms/new" element={<FormEditor />} />
        <Route path="forms/:formId" element={<FormResponses />} />
        <Route path="forms/:formId/edit" element={<FormEditor />} />
        <Route path="archive" element={<Archive />} />
        <Route path="analytics" element={<Analytics />} />
        <Route path="audit" element={<AuditLog />} />
        <Route path="users" element={<Users />} />
        <Route path="roles" element={<Roles />} />
        <Route path="sites" element={<Sites />} />
        <Route path="sites/new" element={<NewSite />} />
        <Route path="sites/:id/:section?" element={<SiteSettings />} />
        <Route path="settings/:section?" element={<Settings />} />
        <Route path="plugins" element={<Plugins />} />
      </Route>
    </Route>
    <Route path="*" element={<Navigate to="/" replace />} />
  </>,
);

function AppRoutes() {
  return useRoutes(routes);
}

function preloadElement(element: ReactNode) {
  Children.forEach(element, (child) => {
    if (!isValidElement<{ children?: ReactNode }>(child)) return;
    const { preload } = child.type as Partial<typeof Analytics>;
    // A failed download is reported when the page is shown.
    preload?.().catch(() => undefined);
    preloadElement(child.props.children);
  });
}

/** Starts downloading everything the page at `path` shows. */
export function preloadRoute(path: string) {
  for (const match of matchRoutes(routes, path) ?? []) {
    preloadElement(match.route.element);
  }
}

function App() {
  return (
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <TooltipProvider>
          <AuthProvider>
            <BrowserRouter>
              <Suspense fallback={<FullScreenLoader />}>
                <PasswordChangeGate>
                  <AppRoutes />
                </PasswordChangeGate>
              </Suspense>
            </BrowserRouter>
            <Toaster position="top-right" richColors />
          </AuthProvider>
        </TooltipProvider>
      </QueryClientProvider>
    </ThemeProvider>
  );
}

export default App;
