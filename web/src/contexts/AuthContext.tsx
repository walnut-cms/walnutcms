import { useQueryClient } from '@tanstack/react-query';
import {
  type ComponentProps,
  createContext,
  type ReactNode,
  startTransition,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Button } from '@/components/ui/button';
import { changeUILanguage, i18n } from '@/i18n';
import { rememberUILocale } from '@/i18n/locales';
import {
  type ApiError,
  api,
  setPasswordChangePendingHandler,
  setReauthenticationHandler,
  setSessionResyncHandler,
} from '@/lib/api';
import {
  clearDeviceSession,
  createDeviceKey,
  persistDeviceSession,
} from '@/lib/deviceProof';
import { onDemand } from '@/lib/onDemand';
import {
  announceSessionChange,
  onSessionChangedElsewhere,
} from '@/lib/sessionBroadcast';

export interface PasswordChangeStatus {
  pending: boolean;
  expires_at?: string;
}

export interface AuthUser {
  password_change?: PasswordChangeStatus;
  id: string;
  email: string;
  name: string;
  /** Picture and bio that a byline shows readers beside the name. */
  avatar_url?: string;
  bio?: string;
  role: string;
  is_verified: boolean;
  is_approved: boolean;
  is_active: boolean;
  must_change_password?: boolean;
  two_factor_enabled?: boolean;
  two_factor_required?: boolean;
  permissions?: string[];
  ui_locale?: string;
}

/** The account must enroll an authenticator before it can use the admin. */
export function needsTwoFactorSetup(user: AuthUser | null | undefined) {
  return Boolean(user?.two_factor_required && !user.two_factor_enabled);
}

export type LoginResult =
  | { status: 'authenticated'; user: AuthUser }
  | {
      status: 'two_factor_required';
      expiresAt: string;
    };

interface AuthContextType {
  user: AuthUser | null;
  isLoading: boolean;
  isAuthenticated: boolean;
  login: (email: string, password: string) => Promise<LoginResult>;
  verifyTwoFactor: (code: string) => Promise<{
    user: AuthUser;
    recoveryCodeUsed?: boolean;
    recoveryCodesRemaining?: number;
  }>;
  cancelTwoFactorLogin: () => void;
  refreshUser: () => Promise<AuthUser>;
  logout: () => Promise<void>;
  register: (
    email: string,
    password: string,
    name: string,
  ) => Promise<RegistrationResult>;
  claimSetup: (
    token: string,
    email: string,
    password: string,
    name: string,
  ) => Promise<AuthUser>;
  verifyEmail: (token: string) => Promise<{ message: string }>;
  changePassword: (
    currentPassword: string,
    newPassword: string,
  ) => Promise<boolean>;
  refreshPasswordChange: () => Promise<PasswordChangeStatus>;
  confirmPasswordChange: (code: string) => Promise<void>;
}

interface AuthSession {
  id: string;
  key_thumbprint: string;
  expires_at: string;
}

interface AuthSessionResponse {
  user?: AuthUser;
  session?: AuthSession;
}

interface AuthenticatedResponse {
  user: AuthUser;
  session: AuthSession;
  recovery_code_used?: boolean;
  recovery_codes_remaining?: number;
}

export interface RegistrationResult extends AuthSessionResponse {
  message: string;
  requires_email_verification?: boolean;
  requires_approval?: boolean;
}

interface PendingTwoFactorLogin {
  challengeToken: string;
  device: Awaited<ReturnType<typeof createDeviceKey>>;
}

// Asked for rarely, so it is downloaded the first time it opens, with the
// text it shows.
const ReauthenticationDialog = onDemand<
  ComponentProps<
    typeof import('@/components/account/ReauthenticationDialog').ReauthenticationDialog
  > & { onOpenChange: (open: boolean) => void }
>(async () => {
  const [{ ReauthenticationDialog }] = await Promise.all([
    import('@/components/account/ReauthenticationDialog'),
    i18n.loadNamespaces('account'),
  ]);
  return ReauthenticationDialog;
});

const AuthContext = createContext<AuthContextType | undefined>(undefined);

export function AuthProvider({ children }: { children: ReactNode }) {
  const { t } = useTranslation('auth');
  const [user, setUser] = useState<AuthUser | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [sessionError, setSessionError] = useState('');
  const [reauthOpen, setReauthOpen] = useState(false);
  // Remounts the re-authentication form for every prompt.
  const [reauthPrompt, setReauthPrompt] = useState(0);
  const reauthResolvers = useRef<Array<(confirmed: boolean) => void>>([]);
  const passwordStatusSequence = useRef(0);
  const pendingTwoFactorLogin = useRef<PendingTwoFactorLogin | null>(null);
  const queryClient = useQueryClient();
  const sessionUserId = useRef<string | null>(null);
  // The running session check, or null when none is running.
  const sessionValidation = useRef<Promise<void> | null>(null);
  const sessionResync = useRef<Promise<void> | null>(null);
  // A session change arrived after the running re-read started.
  const sessionResyncQueued = useRef(false);

  // Cached server data belongs to the account that fetched it, so it is
  // discarded whenever a signed-in account ends or is replaced. Signing in
  // from a signed-out state needs nothing: every sign-out already discarded
  // the previous account's data.
  const applySessionUser = useCallback(
    (next: AuthUser | null) => {
      const previousId = sessionUserId.current;
      const nextId = next?.id ?? null;
      sessionUserId.current = nextId;
      if (previousId !== null && previousId !== nextId) {
        // Cancel first so late responses cannot repopulate the cache.
        void queryClient.cancelQueries();
        queryClient.getMutationCache().clear();
        if (nextId === null) {
          // Signed out: the protected tree unmounts in this same update.
          queryClient.removeQueries();
        } else {
          // Account replaced in place (for example by another tab): blank
          // every query and refetch the mounted ones as the new account.
          void queryClient.resetQueries();
        }
      }
      setUser(next);
    },
    [queryClient],
  );

  // The dashboard follows the signed-in user's language, and remembers it
  // so the sign-in page shows it next time.
  const uiLocale = user?.ui_locale;
  useEffect(() => {
    if (!uiLocale) return;
    rememberUILocale(uiLocale);
    void changeUILanguage(uiLocale);
  }, [uiLocale]);

  const finishReauthentication = useCallback((confirmed: boolean) => {
    for (const resolve of reauthResolvers.current.splice(0)) {
      resolve(confirmed);
    }
    setReauthOpen(false);
  }, []);

  useEffect(() => {
    setReauthenticationHandler(
      () =>
        new Promise<boolean>((resolve) => {
          reauthResolvers.current.push(resolve);
          // Concurrent requests share one prompt; the first starts it.
          if (reauthResolvers.current.length === 1) {
            setReauthPrompt((prompt) => prompt + 1);
          }
          setReauthOpen(true);
        }),
    );
    return () => {
      setReauthenticationHandler(null);
      for (const resolve of reauthResolvers.current.splice(0)) {
        resolve(false);
      }
    };
  }, []);

  const clearUnauthorizedSession = useCallback(
    async (sequence: number) => {
      if (sequence !== passwordStatusSequence.current) return;
      applySessionUser(null);
      finishReauthentication(false);
      await clearDeviceSession().catch(() => undefined);
    },
    [applySessionUser, finishReauthentication],
  );

  const validateSession = useCallback(async () => {
    const sequence = ++passwordStatusSequence.current;
    let finishValidation!: () => void;
    const validation = new Promise<void>((resolve) => {
      finishValidation = resolve;
    });
    sessionValidation.current = validation;
    setIsLoading(true);
    setSessionError('');
    let signedInUser: AuthUser | null = null;
    let failureMessage = '';
    try {
      try {
        signedInUser = await api.get<AuthUser>('/auth/me', {
          cache: 'no-store',
        });
      } catch (error) {
        if (sequence !== passwordStatusSequence.current) return;
        if ((error as Partial<ApiError>).status === 401) {
          await clearUnauthorizedSession(sequence);
        } else {
          failureMessage = i18n.t('auth:session.checkFailed');
        }
      }
      if (sequence !== passwordStatusSequence.current) return;
      // Finishing the check mounts the requested route, whose page is lazily
      // loaded. As a transition, the loading state stays up until that page
      // is ready, instead of React committing the Suspense fallback and then
      // holding the page back for its 300ms fallback throttle. The outcome is
      // applied in one transition so no render sees loading finished without
      // the user.
      startTransition(() => {
        if (signedInUser) applySessionUser(signedInUser);
        setSessionError(failureMessage);
        setIsLoading(false);
      });
    } finally {
      if (sessionValidation.current === validation) {
        sessionValidation.current = null;
      }
      finishValidation();
    }
  }, [applySessionUser, clearUnauthorizedSession]);

  useEffect(() => {
    void validateSession();
    return () => {
      passwordStatusSequence.current++;
    };
  }, [validateSession]);

  const login = useCallback(
    async (email: string, password: string): Promise<LoginResult> => {
      const pendingDevice = await createDeviceKey();
      const response = await api.post<
        | AuthenticatedResponse
        | {
            requires_two_factor: true;
            challenge_token: string;
            expires_at: string;
          }
      >('/auth/login', {
        email,
        password,
        device_name: navigator.userAgent,
        device_public_key: pendingDevice.publicKey,
      });
      if ('requires_two_factor' in response) {
        pendingTwoFactorLogin.current = {
          challengeToken: response.challenge_token,
          device: pendingDevice,
        };
        return {
          status: 'two_factor_required',
          expiresAt: response.expires_at,
        };
      }
      passwordStatusSequence.current++;
      await persistDeviceSession(pendingDevice, response.session);
      applySessionUser(response.user);
      announceSessionChange();
      return { status: 'authenticated', user: response.user };
    },
    [applySessionUser],
  );

  const verifyTwoFactor = useCallback(
    async (code: string) => {
      const pending = pendingTwoFactorLogin.current;
      if (!pending) {
        throw new Error(i18n.t('errors:codes.two_factor_challenge_expired'));
      }
      const response = await api.post<AuthenticatedResponse>(
        '/auth/two-factor/verify',
        {
          challenge_token: pending.challengeToken,
          code,
        },
      );
      passwordStatusSequence.current++;
      await persistDeviceSession(pending.device, response.session);
      pendingTwoFactorLogin.current = null;
      applySessionUser(response.user);
      announceSessionChange();
      return {
        user: response.user,
        recoveryCodeUsed: response.recovery_code_used,
        recoveryCodesRemaining: response.recovery_codes_remaining,
      };
    },
    [applySessionUser],
  );

  const cancelTwoFactorLogin = useCallback(() => {
    pendingTwoFactorLogin.current = null;
  }, []);

  const refreshUser = useCallback(async () => {
    const sequence = ++passwordStatusSequence.current;
    try {
      const current = await api.get<AuthUser>('/auth/me', {
        cache: 'no-store',
      });
      if (sequence === passwordStatusSequence.current) {
        applySessionUser(current);
      }
      return current;
    } catch (error) {
      if ((error as Partial<ApiError>).status === 401) {
        await clearUnauthorizedSession(sequence);
      }
      throw error;
    }
  }, [applySessionUser, clearUnauthorizedSession]);

  const logout = useCallback(async () => {
    passwordStatusSequence.current++;
    // Local sign-out proceeds even if the server session is already gone.
    await api.post('/auth/logout', {}).catch(() => undefined);
    await clearDeviceSession().catch(() => undefined);
    applySessionUser(null);
    setSessionError('');
    setIsLoading(false);
    announceSessionChange();
  }, [applySessionUser]);

  const register = useCallback(
    async (email: string, password: string, name: string) => {
      const pendingDevice = await createDeviceKey();
      const result = await api.post<RegistrationResult>('/auth/register', {
        email,
        password,
        name,
        device_name: navigator.userAgent,
        device_public_key: pendingDevice.publicKey,
      });
      if (result.session) {
        passwordStatusSequence.current++;
        await persistDeviceSession(pendingDevice, result.session);
      }
      if (result.user) applySessionUser(result.user);
      if (result.session) announceSessionChange();
      return result;
    },
    [applySessionUser],
  );

  const claimSetup = useCallback(
    async (token: string, email: string, password: string, name: string) => {
      const pendingDevice = await createDeviceKey();
      const result = await api.post<Required<AuthSessionResponse>>(
        '/setup/claim',
        {
          token,
          email,
          password,
          name,
          device_name: navigator.userAgent,
          device_public_key: pendingDevice.publicKey,
        },
      );
      passwordStatusSequence.current++;
      await persistDeviceSession(pendingDevice, result.session);
      applySessionUser(result.user);
      announceSessionChange();
      return result.user;
    },
    [applySessionUser],
  );

  const verifyEmail = useCallback(
    async (token: string): Promise<{ message: string }> =>
      api.post('/auth/verify-email', { token }),
    [],
  );

  const changePassword = useCallback(
    async (currentPassword: string, newPassword: string) => {
      const response = await api.post<{
        requires_two_factor?: boolean;
        expires_at?: string;
      }>('/auth/change-password', {
        current_password: currentPassword,
        new_password: newPassword,
      });
      passwordStatusSequence.current++;
      setUser((currentUser) =>
        currentUser
          ? {
              ...currentUser,
              must_change_password: response.requires_two_factor
                ? currentUser.must_change_password
                : false,
              password_change: {
                pending: !!response.requires_two_factor,
                expires_at: response.expires_at,
              },
            }
          : currentUser,
      );
      // Staging or completing the change applies to every tab's session.
      announceSessionChange();
      return !response.requires_two_factor;
    },
    [],
  );

  const refreshPasswordChange = useCallback(async () => {
    const sequence = ++passwordStatusSequence.current;
    const status = await api.get<PasswordChangeStatus>(
      '/auth/change-password',
      { cache: 'no-store' },
    );
    if (sequence === passwordStatusSequence.current) {
      setUser((current) =>
        current ? { ...current, password_change: status } : current,
      );
    }
    return status;
  }, []);

  const confirmPasswordChange = useCallback(async (code: string) => {
    await api.post('/auth/change-password/confirm', { code });
    passwordStatusSequence.current++;
    setUser((current) =>
      current
        ? {
            ...current,
            must_change_password: false,
            password_change: { pending: false },
          }
        : current,
    );
    announceSessionChange();
  }, []);

  useEffect(() => {
    setPasswordChangePendingHandler(() => {
      passwordStatusSequence.current++;
      finishReauthentication(false);
      setUser((current) =>
        current ? { ...current, password_change: { pending: true } } : current,
      );
      void refreshPasswordChange().catch(() => undefined);
    });
    return () => setPasswordChangePendingHandler(null);
  }, [finishReauthentication, refreshPasswordChange]);

  // The session is never polled. The server checks it on every request, so
  // the admin re-reads it only when a response or another tab shows that it
  // changed. Triggers during a read share it, then queue one more read: the
  // running read may have been answered before the change. A running session
  // check applies its own result, so re-reads wait for it instead of racing
  // it.
  const resyncSession = useCallback(() => {
    sessionResyncQueued.current = true;
    if (sessionResync.current) return;
    sessionResync.current = (async () => {
      while (sessionResyncQueued.current) {
        while (sessionValidation.current) await sessionValidation.current;
        sessionResyncQueued.current = false;
        await refreshUser().catch(() => undefined);
      }
    })().finally(() => {
      sessionResync.current = null;
    });
  }, [refreshUser]);

  useEffect(() => {
    setSessionResyncHandler(() => {
      // Signed out, there is no displayed session to correct, and a sign-in
      // in progress applies its own result.
      if (sessionUserId.current !== null) resyncSession();
    });
    return () => setSessionResyncHandler(null);
  }, [resyncSession]);

  useEffect(() => onSessionChangedElsewhere(resyncSession), [resyncSession]);

  const contextValue = useMemo<AuthContextType>(
    () => ({
      user,
      isLoading,
      isAuthenticated: !!user,
      login,
      verifyTwoFactor,
      cancelTwoFactorLogin,
      refreshUser,
      logout,
      register,
      claimSetup,
      verifyEmail,
      changePassword,
      refreshPasswordChange,
      confirmPasswordChange,
    }),
    [
      cancelTwoFactorLogin,
      changePassword,
      refreshPasswordChange,
      confirmPasswordChange,
      claimSetup,
      isLoading,
      login,
      logout,
      refreshUser,
      register,
      user,
      verifyEmail,
      verifyTwoFactor,
    ],
  );

  return (
    <>
      <AuthContext.Provider value={contextValue}>
        {sessionError ? (
          <main className="flex min-h-screen items-center justify-center bg-background p-4">
            <div className="flex w-full max-w-sm flex-col items-center gap-4 text-center">
              <BrandIcon className="size-8" />
              <div className="space-y-1">
                <h1 className="font-display text-xl font-semibold tracking-tight">
                  {t('session.unreachable')}
                </h1>
                <p role="alert" className="text-sm text-muted-foreground">
                  {sessionError}
                </p>
              </div>
              <div className="flex flex-wrap justify-center gap-2">
                <Button variant="outline" onClick={() => void logout()}>
                  {t('session.signOut')}
                </Button>
                <Button onClick={() => void validateSession()}>
                  {t('session.retry')}
                </Button>
              </div>
            </div>
          </main>
        ) : (
          children
        )}
      </AuthContext.Provider>
      <ReauthenticationDialog
        key={reauthPrompt}
        open={reauthOpen}
        twoFactorEnabled={!!user?.two_factor_enabled}
        onResolve={finishReauthentication}
        // Called when the download fails, so the request does not wait forever.
        onOpenChange={finishReauthentication}
      />
    </>
  );
}

export function useAuth() {
  const context = useContext(AuthContext);
  if (context === undefined) {
    throw new Error('useAuth must be used within an AuthProvider');
  }
  return context;
}
