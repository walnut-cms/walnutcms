import { type FormEvent, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Navigate } from 'react-router';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { FullScreenLoader } from '@/components/ui/full-screen-loader';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { useAuth } from '@/contexts/AuthContext';
import type { ApiError } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

export function VerifyPasswordChange() {
  const {
    user,
    isLoading,
    logout,
    refreshPasswordChange,
    confirmPasswordChange,
  } = useAuth();
  const { t } = useTranslation(['auth', 'common']);
  const [code, setCode] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(Date.now());
  const expiresAt = user?.password_change?.expires_at;
  const remaining = expiresAt
    ? Math.max(0, Math.ceil((Date.parse(expiresAt) - now) / 1000))
    : null;

  const needsStatus =
    !!user?.password_change?.pending && (!expiresAt || remaining === 0);

  useEffect(() => {
    const interval = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(interval);
  }, []);

  useEffect(() => {
    if (!needsStatus) return;
    let active = true;
    void refreshPasswordChange().catch(() => {
      if (active) setError(t('verifyPasswordChange.checkFailed'));
    });
    return () => {
      active = false;
    };
  }, [needsStatus, refreshPasswordChange, t]);

  async function retry() {
    setBusy(true);
    setError('');
    try {
      await refreshPasswordChange();
    } catch {
      setError(t('verifyPasswordChange.checkFailed'));
    } finally {
      setBusy(false);
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await confirmPasswordChange(code);
      setCode('');
      toast.success(t('verifyPasswordChange.changed'));
    } catch (failure) {
      setCode('');
      setError(errorMessage(failure, t('verifyPasswordChange.verifyFailed')));
      const errorCode = (failure as Partial<ApiError>).code;
      if (
        errorCode === 'password_change_expired' ||
        errorCode === 'password_change_stale'
      ) {
        await refreshPasswordChange().catch(() => undefined);
      }
    } finally {
      setBusy(false);
    }
  }

  if (isLoading) return <FullScreenLoader label={t('common:loading')} />;
  if (!user) return <Navigate to="/login" replace />;
  if (!user.password_change?.pending) {
    return (
      <Navigate
        to={
          user.must_change_password ? '/change-password' : '/account/security'
        }
        replace
      />
    );
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-sidebar px-4 py-12 sm:px-6">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle>{t('verifyPasswordChange.title')}</CardTitle>
          <CardDescription>
            {t('verifyPasswordChange.description')}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            {remaining === null
              ? t('verifyPasswordChange.checkingWindow')
              : remaining === 0
                ? t('verifyPasswordChange.checkingExpiry')
                : t('verifyPasswordChange.remaining', {
                    time: `${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, '0')}`,
                  })}
          </p>
          <form onSubmit={submit} className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="password-change-code">
                {t('verifyPasswordChange.code')}
              </Label>
              <Input
                id="password-change-code"
                inputMode="numeric"
                autoComplete="one-time-code"
                pattern="[0-9]{6}"
                maxLength={6}
                value={code}
                onChange={(event) =>
                  setCode(event.target.value.replace(/\D/g, ''))
                }
                required
                disabled={busy || remaining === 0 || remaining === null}
              />
            </div>
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            <Button
              type="submit"
              className="w-full"
              disabled={
                busy ||
                code.length !== 6 ||
                remaining === 0 ||
                remaining === null
              }
            >
              {busy
                ? t('verifyEmail.verifying')
                : t('verifyPasswordChange.submit')}
            </Button>
          </form>
          {error && (
            <Button
              variant="outline"
              className="w-full"
              disabled={busy}
              onClick={() => void retry()}
            >
              {t('verifyPasswordChange.retry')}
            </Button>
          )}
          <Button
            variant="outline"
            className="w-full"
            onClick={() => void logout()}
          >
            {t('session.signOut')}
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
