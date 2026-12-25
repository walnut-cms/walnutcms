import {
  ArrowRight,
  CheckCircle,
  Circle,
  CircleNotch,
  Key,
  Terminal,
  UserCircle,
  WarningCircle,
} from '@phosphor-icons/react';

import {
  type FormEvent,
  type ReactNode,
  useCallback,
  useEffect,
  useState,
} from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { useTwoFactorEnrollment } from '@/components/account/TwoFactorEnrollment';
import { AuthenticatorStep } from '@/components/onboarding/AuthenticatorStep';
import {
  CommandSnippet,
  OnboardingShell,
  OnboardingStep,
  StepActions,
  type StepDirection,
  StepProgress,
} from '@/components/onboarding/OnboardingShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import { PasswordInput } from '@/components/ui/password-input';
import { needsTwoFactorSetup, useAuth } from '@/contexts/AuthContext';
import { type ApiError, api } from '@/lib/api';
import { formatRelativeTime } from '@/lib/format';
import { meetsPasswordLength, PASSWORD_MIN_LENGTH } from '@/lib/passwordPolicy';
import { cn } from '@/lib/utils';

type SetupStatusState = 'token_required' | 'claim_ready' | 'initialized';

interface SetupStatus {
  state: SetupStatusState;
  token_expires_at?: string;
}

const STEPS = ['token', 'account', 'password', 'security', 'ready'] as const;

type Step = (typeof STEPS)[number];

/** How often the token screen re-checks for a token created on the server. */
const TOKEN_POLL_MS = 4000;

const TOKEN_COMMAND = 'walnutcms setup token create';
const ROTATE_COMMAND = 'walnutcms setup token create --rotate';
const SOURCE_COMMAND = 'go run ./cmd/server setup token create';

/**
 * First-run onboarding: claim the instance with the one-time setup token,
 * create the owner account, offer an authenticator, then point at the first
 * site.
 */
export function Setup() {
  const { t } = useTranslation(['auth', 'common']);
  const navigate = useNavigate();
  const { claimSetup, user } = useAuth();

  const [status, setStatus] = useState<SetupStatus | null>(null);
  const [statusError, setStatusError] = useState('');
  const [step, setStep] = useState<Step>('token');
  const [direction, setDirection] = useState<StepDirection>('forward');

  const [token, setToken] = useState('');
  const [tokenError, setTokenError] = useState('');
  const [isVerifying, setIsVerifying] = useState(false);

  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [accountError, setAccountError] = useState('');

  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [passwordError, setPasswordError] = useState('');
  const [isClaiming, setIsClaiming] = useState(false);

  const goTo = useCallback((next: Step, nextDirection: StepDirection) => {
    setDirection(nextDirection);
    setStep(next);
  }, []);

  const twoFactor = useTwoFactorEnrollment({
    onFinished: () => goTo('ready', 'forward'),
  });

  const claimed = step === 'security' || step === 'ready';

  const loadStatus = useCallback(async () => {
    try {
      const next = await api.get<SetupStatus>('/setup/status');
      if (next.state === 'initialized') {
        navigate('/', { replace: true });
        return;
      }
      setStatus(next);
      setStatusError('');
    } catch {
      setStatusError(t('setup.statusFailed'));
      setStatus((current) => current ?? { state: 'token_required' });
    }
  }, [navigate, t]);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  // Wait for the token to be created on the server instead of asking for a
  // manual refresh. Hidden tabs skip the check.
  const waitingForToken = !claimed && status?.state === 'token_required';
  useEffect(() => {
    if (!waitingForToken) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void loadStatus();
    }, TOKEN_POLL_MS);
    return () => window.clearInterval(timer);
  }, [waitingForToken, loadStatus]);

  const handleToken = async (event: FormEvent) => {
    event.preventDefault();
    const value = token.trim();
    if (!value) return;
    setTokenError('');
    setIsVerifying(true);
    try {
      await api.post('/setup/token/verify', { token: value });
      setToken(value);
      goTo('account', 'forward');
    } catch (error) {
      const typed = error as Partial<ApiError>;
      if (typed.code === 'already_initialized') {
        navigate('/', { replace: true });
      } else if (typed.code === 'invalid_or_expired_setup_token') {
        setTokenError(t('setup.token.invalid'));
        void loadStatus();
      } else {
        setTokenError(typed.message || t('setup.token.verifyFailed'));
      }
    } finally {
      setIsVerifying(false);
    }
  };

  const handleAccount = (event: FormEvent) => {
    event.preventDefault();
    setAccountError('');
    goTo('password', 'forward');
  };

  const passwordLongEnough = meetsPasswordLength(password);
  const passwordsMatch =
    confirmPassword.length > 0 && password === confirmPassword;

  const handleClaim = async (event: FormEvent) => {
    event.preventDefault();
    if (!passwordLongEnough || !passwordsMatch) return;
    setPasswordError('');
    setIsClaiming(true);
    try {
      await claimSetup(token, email.trim(), password, name.trim());
      setPassword('');
      setConfirmPassword('');
      goTo('security', 'forward');
    } catch (error) {
      const typed = error as Partial<ApiError>;
      if (typed.code === 'already_initialized') {
        navigate('/', { replace: true });
      } else if (typed.code === 'invalid_or_expired_setup_token') {
        setToken('');
        setTokenError(t('setup.password.tokenExpired'));
        void loadStatus();
        goTo('token', 'back');
      } else if (typeof typed.details?.email === 'string') {
        setAccountError(typed.details.email);
        goTo('account', 'back');
      } else {
        setPasswordError(typed.message || t('setup.password.claimFailed'));
      }
    } finally {
      setIsClaiming(false);
    }
  };

  const stepIndex = STEPS.indexOf(step);

  let content: ReactNode;
  if (!status) {
    content = (
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        <CircleNotch className="size-4 animate-spin" />
        {t('setup.checking')}
      </div>
    );
  } else if (step === 'token' && status.state === 'token_required') {
    content = (
      <OnboardingStep
        key="token-required"
        direction={direction}
        icon={<Terminal />}
        title={t('setup.create.title')}
        description={t('setup.create.description')}
      >
        <div className="space-y-3">
          <CommandSnippet
            command={TOKEN_COMMAND}
            label={t('setup.create.copy')}
          />
          <p className="text-xs text-muted-foreground">
            <Trans
              t={t}
              i18nKey="setup.create.source"
              values={{ command: SOURCE_COMMAND }}
              components={{ code: <code className="font-mono" /> }}
            />
          </p>
        </div>
        {(statusError || tokenError) && (
          <Notice tone="danger" className="mt-6">
            <WarningCircle />
            <span>{statusError || tokenError}</span>
          </Notice>
        )}
        <div className="mt-8 flex items-center justify-between gap-3 rounded-lg border border-border px-3 py-2.5">
          <span className="flex items-center gap-2.5 text-sm text-muted-foreground">
            <span className="relative flex size-2">
              <span className="absolute inline-flex size-full animate-ping rounded-full bg-muted-foreground/40" />
              <span className="relative inline-flex size-2 rounded-full bg-muted-foreground" />
            </span>
            {t('setup.create.waiting')}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => void loadStatus()}
          >
            {t('setup.create.checkNow')}
          </Button>
        </div>
      </OnboardingStep>
    );
  } else if (step === 'token') {
    content = (
      <OnboardingStep
        key="token"
        direction={direction}
        icon={<Key />}
        title={t('setup.token.title')}
        description={t('setup.token.description')}
      >
        <form onSubmit={handleToken} className="space-y-1.5">
          <Label htmlFor="setup-token">{t('setup.token.label')}</Label>
          <Input
            id="setup-token"
            value={token}
            onChange={(event) => {
              setToken(event.target.value);
              setTokenError('');
            }}
            placeholder="wlc_setup_..."
            className="font-mono"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={tokenError ? true : undefined}
            aria-describedby="setup-token-hint"
            autoFocus
          />
          <TokenExpiry
            id="setup-token-hint"
            expiresAt={status.token_expires_at}
            onExpired={loadStatus}
          />
          {tokenError && (
            <Notice tone="danger" className="mt-4">
              <WarningCircle />
              <span>{tokenError}</span>
            </Notice>
          )}
          <StepActions>
            <Button type="submit" disabled={!token.trim() || isVerifying}>
              {isVerifying ? <CircleNotch className="animate-spin" /> : null}
              {isVerifying ? t('setup.token.checking') : t('setup.continue')}
              {!isVerifying && <ArrowRight />}
            </Button>
          </StepActions>
        </form>
        <details className="group mt-8 text-sm">
          <summary className="cursor-pointer text-muted-foreground transition-colors hover:text-foreground">
            {t('setup.token.lost')}
          </summary>
          <div className="mt-3 space-y-2">
            <p className="text-muted-foreground">{t('setup.token.lostHint')}</p>
            <CommandSnippet
              command={ROTATE_COMMAND}
              label={t('setup.token.copyRotate')}
            />
          </div>
        </details>
      </OnboardingStep>
    );
  } else if (step === 'account') {
    content = (
      <OnboardingStep
        key="account"
        direction={direction}
        icon={<UserCircle />}
        title={t('setup.account.title')}
        description={t('setup.account.description')}
      >
        <form onSubmit={handleAccount} className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="setup-name">
              {t('login.fields.name')}{' '}
              <span className="font-normal text-muted-foreground">
                {t('setup.account.optional')}
              </span>
            </Label>
            <Input
              id="setup-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              autoComplete="name"
              placeholder={t('setup.account.namePlaceholder')}
              autoFocus
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="setup-email">{t('login.fields.email')}</Label>
            <Input
              id="setup-email"
              type="email"
              value={email}
              onChange={(event) => {
                setEmail(event.target.value);
                setAccountError('');
              }}
              autoComplete="email"
              placeholder={t('login.fields.emailPlaceholder')}
              aria-invalid={accountError ? true : undefined}
              required
            />
          </div>
          {accountError && (
            <Notice tone="danger">
              <WarningCircle />
              <span>{accountError}</span>
            </Notice>
          )}
          <StepActions onBack={() => goTo('token', 'back')}>
            <Button type="submit">
              <span>{t('setup.continue')}</span>
              <ArrowRight />
            </Button>
          </StepActions>
        </form>
      </OnboardingStep>
    );
  } else if (step === 'password') {
    content = (
      <OnboardingStep
        key="password"
        direction={direction}
        icon={<Key />}
        title={t('setup.password.title')}
        description={t('setup.password.description', {
          count: PASSWORD_MIN_LENGTH,
        })}
      >
        <form onSubmit={handleClaim} className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="setup-password">{t('login.fields.password')}</Label>
            <PasswordInput
              id="setup-password"
              visible={showPassword}
              onVisibleChange={setShowPassword}
              value={password}
              onChange={(event) => {
                setPassword(event.target.value);
                setPasswordError('');
              }}
              autoComplete="new-password"
              aria-invalid={passwordError ? true : undefined}
              autoFocus
              required
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="setup-confirm-password">
              {t('setup.password.confirm')}
            </Label>
            <Input
              id="setup-confirm-password"
              type={showPassword ? 'text' : 'password'}
              value={confirmPassword}
              onChange={(event) => setConfirmPassword(event.target.value)}
              autoComplete="new-password"
              required
            />
          </div>
          <ul
            className="space-y-1.5"
            aria-label={t('setup.password.requirements')}
          >
            <Requirement met={passwordLongEnough}>
              {t('setup.password.length', { count: PASSWORD_MIN_LENGTH })}
            </Requirement>
            <Requirement met={passwordsMatch}>
              {t('setup.password.match')}
            </Requirement>
          </ul>
          {passwordError && (
            <Notice tone="danger">
              <WarningCircle />
              <span>{passwordError}</span>
            </Notice>
          )}
          <StepActions
            onBack={() => goTo('account', 'back')}
            backDisabled={isClaiming}
          >
            <Button
              type="submit"
              disabled={!passwordLongEnough || !passwordsMatch || isClaiming}
            >
              {isClaiming && <CircleNotch className="animate-spin" />}
              {isClaiming
                ? t('setup.password.creating')
                : t('setup.password.create')}
            </Button>
          </StepActions>
        </form>
      </OnboardingStep>
    );
  } else if (step === 'security') {
    content = (
      <AuthenticatorStep
        flow={twoFactor}
        direction={direction}
        eyebrow={
          <>
            <CheckCircle weight="fill" />
            {t('setup.security.created')}
          </>
        }
        title={t('setup.security.title')}
        description={t('setup.security.description')}
        secondaryAction={
          needsTwoFactorSetup(user) ? null : (
            <Button
              type="button"
              variant="ghost"
              onClick={() => goTo('ready', 'forward')}
            >
              {t('setup.security.skip')}
            </Button>
          )
        }
      />
    );
  } else {
    content = (
      <OnboardingStep
        key="ready"
        direction={direction}
        mark={<FinishMark />}
        title={t('setup.ready.title')}
        description={t('setup.ready.description')}
      >
        <StepActions>
          <Button onClick={() => navigate('/sites/new', { replace: true })}>
            <span>{t('setup.ready.createSite')}</span>
            <ArrowRight />
          </Button>
          <Button
            variant="ghost"
            onClick={() => navigate('/', { replace: true })}
          >
            {t('setup.ready.dashboard')}
          </Button>
        </StepActions>
      </OnboardingStep>
    );
  }

  return (
    <OnboardingShell>
      {status && (
        <StepProgress
          steps={STEPS.map((item) => t(`setup.steps.${item}`))}
          current={stepIndex}
        />
      )}
      {content}
    </OnboardingShell>
  );
}

/** "Expires in 54 minutes", kept current, and a re-check once it lapses. */
function TokenExpiry({
  id,
  expiresAt,
  onExpired,
}: {
  id: string;
  expiresAt?: string;
  onExpired: () => void;
}) {
  const { t } = useTranslation('auth');
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!expiresAt) return;
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, [expiresAt]);

  const expiry = expiresAt ? new Date(expiresAt).getTime() : Number.NaN;
  const expired = Number.isFinite(expiry) && expiry <= now;

  useEffect(() => {
    if (expired) onExpired();
  }, [expired, onExpired]);

  if (!Number.isFinite(expiry) || expired) return null;
  return (
    <p id={id} className="text-xs text-muted-foreground">
      {t('setup.token.expires', {
        relative: formatRelativeTime(new Date(expiry), '', new Date(now)),
      })}
    </p>
  );
}

function Requirement({ met, children }: { met: boolean; children: ReactNode }) {
  return (
    <li
      className={cn(
        'flex items-center gap-2 text-sm transition-colors duration-200',
        met ? 'text-success' : 'text-muted-foreground',
      )}
    >
      {met ? (
        <CheckCircle weight="fill" className="size-4 shrink-0" />
      ) : (
        <Circle className="size-4 shrink-0" />
      )}
      <span>
        {children}
        <span className="sr-only">{met ? ' (met)' : ' (not met)'}</span>
      </span>
    </li>
  );
}

function FinishMark() {
  return (
    <svg
      viewBox="0 0 48 48"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className="check-draw mb-6 size-12 text-success"
    >
      <circle cx="24" cy="24" r="21" pathLength={1} />
      <path d="M15 24.5l6 6 12-13" pathLength={1} />
    </svg>
  );
}
