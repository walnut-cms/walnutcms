import {
  CheckCircle,
  CircleNotch,
  ShieldCheck,
  WarningCircle,
} from '@phosphor-icons/react';
import { type FormEvent, useEffect, useReducer } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import { PasswordInput } from '@/components/ui/password-input';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { ThemeToggle } from '@/components/ui/theme-toggle';
import { useAuth } from '@/contexts/AuthContext';
import { usePublicSettings } from '@/hooks/usePublicSettings';
import { type ApiError, api } from '@/lib/api';
import { formatTime } from '@/lib/format';
import { PASSWORD_MIN_LENGTH } from '@/lib/passwordPolicy';
import { errorMessage, safeReturnPath } from '@/lib/utils';

interface LoginState {
  activeTab: string;
  email: string;
  password: string;
  name: string;
  error: string;
  success: string;
  isLoading: boolean;
  twoFactorRequired: boolean;
  twoFactorCode: string;
  challengeExpiresAt: string;
  canResendVerification: boolean;
}

type LoginField = 'email' | 'password' | 'name' | 'twoFactorCode';

type LoginAction =
  | { type: 'tabChanged'; value: string }
  | { type: 'fieldChanged'; field: LoginField; value: string }
  | { type: 'requestStarted'; clearSuccess?: boolean }
  | { type: 'requestFailed'; message: string }
  | { type: 'verificationRequired'; message: string }
  | { type: 'requestFinished' }
  | { type: 'errorSet'; message: string }
  | { type: 'successSet'; message: string }
  | { type: 'twoFactorRequired'; expiresAt: string }
  | { type: 'passwordStepRestored' }
  | { type: 'registrationSucceeded'; message: string };

function createLoginState(activeTab: string): LoginState {
  return {
    activeTab,
    email: '',
    password: '',
    name: '',
    error: '',
    success: '',
    isLoading: false,
    twoFactorRequired: false,
    twoFactorCode: '',
    challengeExpiresAt: '',
    canResendVerification: false,
  };
}

function loginReducer(state: LoginState, action: LoginAction): LoginState {
  switch (action.type) {
    case 'tabChanged':
      return { ...state, activeTab: action.value };
    case 'fieldChanged':
      return { ...state, [action.field]: action.value };
    case 'requestStarted':
      return {
        ...state,
        error: '',
        success: action.clearSuccess ? '' : state.success,
        isLoading: true,
        canResendVerification: false,
      };
    case 'requestFailed':
      return { ...state, error: action.message };
    case 'verificationRequired':
      return { ...state, error: action.message, canResendVerification: true };
    case 'requestFinished':
      return { ...state, isLoading: false };
    case 'errorSet':
      return { ...state, error: action.message };
    case 'successSet':
      return { ...state, success: action.message };
    case 'twoFactorRequired':
      return {
        ...state,
        twoFactorRequired: true,
        challengeExpiresAt: action.expiresAt,
        password: '',
      };
    case 'passwordStepRestored':
      return {
        ...state,
        twoFactorRequired: false,
        twoFactorCode: '',
        challengeExpiresAt: '',
        error: '',
      };
    case 'registrationSucceeded':
      return {
        ...state,
        success: action.message,
        activeTab: 'login',
        email: '',
        password: '',
        name: '',
      };
  }
}

export function Login() {
  const { t } = useTranslation('auth');
  const [searchParams] = useSearchParams();
  const [loginState, dispatch] = useReducer(
    loginReducer,
    searchParams.get('register') ? 'register' : 'login',
    createLoginState,
  );
  const {
    activeTab,
    email,
    password,
    name,
    error,
    success,
    isLoading,
    twoFactorRequired,
    twoFactorCode,
    challengeExpiresAt,
    canResendVerification,
  } = loginState;
  const { data: settings } = usePublicSettings();
  const { login, verifyTwoFactor, cancelTwoFactorLogin, register } = useAuth();
  const navigate = useNavigate();

  useEffect(() => {
    let active = true;

    api
      .get<{ state: 'token_required' | 'claim_ready' | 'initialized' }>(
        '/setup/status',
      )
      .then((status) => {
        if (active && status.state !== 'initialized') {
          navigate('/setup', { replace: true });
        }
      })
      .catch(() => undefined);

    return () => {
      active = false;
    };
  }, [navigate]);

  const handleLogin = async (e: FormEvent) => {
    e.preventDefault();
    dispatch({ type: 'requestStarted' });

    try {
      const result = await login(email, password);
      if (result.status === 'two_factor_required') {
        dispatch({ type: 'twoFactorRequired', expiresAt: result.expiresAt });
      } else {
        navigate(safeReturnPath(searchParams.get('next')));
      }
    } catch (err) {
      dispatch({
        type:
          (err as Partial<ApiError>).code === 'email_not_verified'
            ? 'verificationRequired'
            : 'requestFailed',
        message: errorMessage(err, t('login.failed')),
      });
    } finally {
      dispatch({ type: 'requestFinished' });
    }
  };

  const handleTwoFactor = async (e: FormEvent) => {
    e.preventDefault();
    dispatch({ type: 'requestStarted' });
    try {
      const result = await verifyTwoFactor(twoFactorCode);
      if (result.recoveryCodeUsed) {
        const remaining = result.recoveryCodesRemaining ?? 0;
        toast.warning(t('login.recoveryCodeUsed', { count: remaining }));
      }
      navigate(safeReturnPath(searchParams.get('next')));
    } catch (err) {
      dispatch({
        type: 'requestFailed',
        message: errorMessage(err, t('login.verificationFailed')),
      });
    } finally {
      dispatch({ type: 'requestFinished' });
    }
  };

  const backToPassword = () => {
    cancelTwoFactorLogin();
    dispatch({ type: 'passwordStepRestored' });
  };

  const handleRegister = async (e: FormEvent) => {
    e.preventDefault();
    dispatch({ type: 'requestStarted', clearSuccess: true });

    try {
      const response = await register(email, password, name);

      dispatch({
        type: 'registrationSucceeded',
        message: response.message || t('login.registrationSent'),
      });
    } catch (err) {
      dispatch({
        type: 'requestFailed',
        message: errorMessage(err, t('login.registrationFailed')),
      });
    } finally {
      dispatch({ type: 'requestFinished' });
    }
  };

  const handleForgotPassword = async () => {
    if (!email) {
      dispatch({
        type: 'errorSet',
        message: t('login.emailRequired'),
      });
      return;
    }
    dispatch({ type: 'requestStarted' });
    try {
      await api.post('/auth/forgot-password', { email });
      dispatch({
        type: 'successSet',
        message: t('login.resetSent'),
      });
    } catch (err) {
      dispatch({
        type: 'requestFailed',
        message: errorMessage(err, t('login.resetFailed')),
      });
    } finally {
      dispatch({ type: 'requestFinished' });
    }
  };

  const handleResendVerification = async () => {
    dispatch({ type: 'requestStarted' });
    try {
      await api.post('/auth/resend-verification', { email });
      dispatch({
        type: 'successSet',
        message: t('login.verificationSent'),
      });
    } catch (err) {
      dispatch({
        type: 'requestFailed',
        message: errorMessage(err, t('login.verificationResendFailed')),
      });
    } finally {
      dispatch({ type: 'requestFinished' });
    }
  };

  const siteName = settings?.site_name || 'WalnutCMS';
  const registrationEnabled = settings?.registration_enabled ?? true;

  return (
    <div className="flex min-h-screen flex-col bg-sidebar">
      <header className="flex items-center justify-between p-4 sm:p-6">
        <div className="flex items-center gap-2">
          <BrandIcon className="size-5" />
          <span className="font-display text-[15px] font-medium tracking-[-0.02em]">
            {siteName}
          </span>
        </div>
        <ThemeToggle />
      </header>

      <main className="flex flex-1 items-center justify-center px-4 pb-16 sm:px-6">
        <Card className="w-full max-w-md rounded-2xl">
          <CardHeader className="text-center">
            <CardTitle className="text-xl tracking-[-0.02em]">
              {t('login.welcome')}
            </CardTitle>
            <CardDescription>
              {registrationEnabled
                ? t('login.introWithRegister')
                : t('login.intro')}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Tabs
              value={activeTab}
              onValueChange={(value) => dispatch({ type: 'tabChanged', value })}
            >
              {registrationEnabled && (
                <TabsList className="mb-6 grid w-full grid-cols-2">
                  <TabsTrigger value="login">{t('login.signIn')}</TabsTrigger>
                  <TabsTrigger value="register">
                    {t('login.register')}
                  </TabsTrigger>
                </TabsList>
              )}

              <TabsContent value="login">
                {twoFactorRequired ? (
                  <form onSubmit={handleTwoFactor} className="space-y-4">
                    <div className="flex flex-col items-center gap-2 text-center">
                      <div className="flex h-10 w-10 items-center justify-center rounded-full bg-primary/10 text-primary">
                        <ShieldCheck className="h-5 w-5" />
                      </div>
                      <div>
                        <h2 className="font-display font-semibold">
                          {t('login.twoFactor.title')}
                        </h2>
                        <p className="text-sm text-muted-foreground">
                          {t('login.twoFactor.description')}
                        </p>
                      </div>
                    </div>

                    {error && (
                      <div className="flex items-center gap-2.5 rounded-md border border-destructive-solid/20 bg-destructive-solid/10 p-3 text-sm text-destructive">
                        <WarningCircle className="h-4 w-4 shrink-0" />
                        <span>{error}</span>
                      </div>
                    )}

                    <div className="space-y-1.5">
                      <Label htmlFor="two-factor-code">
                        {t('login.twoFactor.codeLabel')}
                      </Label>
                      <Input
                        id="two-factor-code"
                        value={twoFactorCode}
                        onChange={(event) =>
                          dispatch({
                            type: 'fieldChanged',
                            field: 'twoFactorCode',
                            value: event.target.value,
                          })
                        }
                        autoComplete="one-time-code"
                        autoFocus
                        required
                        placeholder="123456"
                      />
                      <p className="text-xs text-muted-foreground">
                        {challengeExpiresAt
                          ? t('login.twoFactor.hintExpires', {
                              time: formatTime(challengeExpiresAt),
                            })
                          : t('login.twoFactor.hint')}
                      </p>
                    </div>

                    <Button
                      type="submit"
                      className="w-full"
                      disabled={isLoading}
                    >
                      {isLoading ? (
                        <>
                          <CircleNotch className="h-4 w-4 animate-spin" />
                          {t('login.twoFactor.verifying')}
                        </>
                      ) : (
                        t('login.twoFactor.verify')
                      )}
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      className="w-full"
                      disabled={isLoading}
                      onClick={backToPassword}
                    >
                      {t('login.twoFactor.back')}
                    </Button>
                  </form>
                ) : (
                  <form onSubmit={handleLogin} className="space-y-4">
                    {error && (
                      <div className="flex items-center gap-2.5 p-3 text-sm bg-destructive-solid/10 border border-destructive-solid/20 rounded-md text-destructive">
                        <WarningCircle className="h-4 w-4 shrink-0" />
                        <span>{error}</span>
                      </div>
                    )}

                    {success && (
                      <Notice tone="success">
                        <CheckCircle />
                        <span>{success}</span>
                      </Notice>
                    )}

                    <div className="space-y-1.5">
                      <Label htmlFor="email">{t('login.fields.email')}</Label>
                      <Input
                        id="email"
                        type="email"
                        placeholder={t('login.fields.emailPlaceholder')}
                        value={email}
                        onChange={(e) =>
                          dispatch({
                            type: 'fieldChanged',
                            field: 'email',
                            value: e.target.value,
                          })
                        }
                        required
                        autoComplete="email"
                      />
                    </div>

                    <div className="space-y-1.5">
                      <Label htmlFor="password">
                        {t('login.fields.password')}
                      </Label>
                      <PasswordInput
                        id="password"
                        placeholder={t('login.fields.passwordPlaceholder')}
                        value={password}
                        onChange={(e) =>
                          dispatch({
                            type: 'fieldChanged',
                            field: 'password',
                            value: e.target.value,
                          })
                        }
                        required
                        autoComplete="current-password"
                      />
                    </div>

                    <Button
                      type="submit"
                      className="w-full"
                      disabled={isLoading}
                    >
                      {isLoading ? (
                        <>
                          <CircleNotch className="h-4 w-4 animate-spin" />
                          {t('login.signingIn')}
                        </>
                      ) : (
                        t('login.signIn')
                      )}
                    </Button>

                    {canResendVerification && (
                      <Button
                        type="button"
                        variant="link"
                        className="w-full"
                        onClick={handleResendVerification}
                        disabled={isLoading}
                      >
                        {t('login.resendVerification')}
                      </Button>
                    )}

                    <Button
                      type="button"
                      variant="link"
                      className="w-full"
                      onClick={handleForgotPassword}
                      disabled={isLoading}
                    >
                      {t('login.forgotPassword')}
                    </Button>
                  </form>
                )}
              </TabsContent>

              {registrationEnabled && (
                <TabsContent value="register">
                  <form onSubmit={handleRegister} className="space-y-4">
                    {error && (
                      <div className="flex items-center gap-2.5 p-3 text-sm bg-destructive-solid/10 border border-destructive-solid/20 rounded-md text-destructive">
                        <WarningCircle className="h-4 w-4 shrink-0" />
                        <span>{error}</span>
                      </div>
                    )}

                    {success && (
                      <Notice tone="success">
                        <CheckCircle />
                        <span>{success}</span>
                      </Notice>
                    )}

                    <div className="space-y-1.5">
                      <Label htmlFor="register-name">
                        {t('login.fields.name')}
                      </Label>
                      <Input
                        id="register-name"
                        type="text"
                        placeholder={t('login.fields.namePlaceholder')}
                        value={name}
                        onChange={(e) =>
                          dispatch({
                            type: 'fieldChanged',
                            field: 'name',
                            value: e.target.value,
                          })
                        }
                        autoComplete="name"
                      />
                    </div>

                    <div className="space-y-1.5">
                      <Label htmlFor="register-email">
                        {t('login.fields.email')}
                      </Label>
                      <Input
                        id="register-email"
                        type="email"
                        placeholder={t('login.fields.emailPlaceholder')}
                        value={email}
                        onChange={(e) =>
                          dispatch({
                            type: 'fieldChanged',
                            field: 'email',
                            value: e.target.value,
                          })
                        }
                        required
                        autoComplete="email"
                      />
                    </div>

                    <div className="space-y-1.5">
                      <Label htmlFor="register-password">
                        {t('login.fields.password')}
                      </Label>
                      <PasswordInput
                        id="register-password"
                        placeholder={t('login.fields.newPasswordPlaceholder')}
                        value={password}
                        onChange={(e) =>
                          dispatch({
                            type: 'fieldChanged',
                            field: 'password',
                            value: e.target.value,
                          })
                        }
                        required
                        autoComplete="new-password"
                        minLength={PASSWORD_MIN_LENGTH}
                      />
                      <p className="text-xs text-muted-foreground">
                        {t('login.fields.passwordMinimum', {
                          count: PASSWORD_MIN_LENGTH,
                        })}
                      </p>
                    </div>

                    <Button
                      type="submit"
                      className="w-full"
                      disabled={isLoading}
                    >
                      {isLoading ? (
                        <>
                          <CircleNotch className="h-4 w-4 animate-spin" />
                          {t('login.creatingAccount')}
                        </>
                      ) : (
                        t('login.createAccount')
                      )}
                    </Button>
                  </form>
                </TabsContent>
              )}
            </Tabs>
          </CardContent>
        </Card>
      </main>

      <footer className="p-6 text-center text-sm text-muted-foreground">
        &copy; {new Date().getFullYear()} {siteName}
      </footer>
    </div>
  );
}
