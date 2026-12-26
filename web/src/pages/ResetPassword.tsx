import { WarningCircle } from '@phosphor-icons/react';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Label } from '@/components/ui/label';
import { PasswordInput } from '@/components/ui/password-input';
import { type ApiError, api } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

const MIN_PASSWORD_LENGTH = 15;

export function ResetPassword() {
  const { t } = useTranslation(['auth', 'account']);
  const [searchParams, setSearchParams] = useSearchParams();
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [reset, setReset] = useState(false);
  const [error, setError] = useState('');
  const token = searchParams.get('token') ?? '';
  // Kept in state because the query string is cleared once the link is used.
  const [invited] = useState(() => searchParams.has('invite'));
  const copy = invited
    ? {
        title: t('acceptInvitation.title'),
        description: t('acceptInvitation.description'),
        submit: t('acceptInvitation.submit'),
        submitting: t('acceptInvitation.submitting'),
        done: t('acceptInvitation.done'),
        doneHint: t('acceptInvitation.doneHint'),
      }
    : {
        title: t('resetPassword.title'),
        description: t('resetPassword.description'),
        submit: t('account:password.update'),
        submitting: t('account:password.updating'),
        done: t('resetPassword.updated'),
        doneHint: t('resetPassword.updatedHint'),
      };

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    if (password.length < MIN_PASSWORD_LENGTH) {
      setError(t('account:password.tooShort', { count: MIN_PASSWORD_LENGTH }));
      return;
    }
    if (password !== confirmPassword) {
      setError(t('account:password.mismatch'));
      return;
    }
    setBusy(true);
    try {
      await api.post('/auth/reset-password', { token, password });
      setReset(true);
      setPassword('');
      setConfirmPassword('');
      setSearchParams({}, { replace: true });
    } catch (failure) {
      setError(
        invited && (failure as Partial<ApiError>).code === 'invalid_token'
          ? t('acceptInvitation.invalid')
          : errorMessage(failure, t('resetPassword.failed')),
      );
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-sidebar px-4 py-12 sm:px-6">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle>
            <h1>{reset ? copy.done : copy.title}</h1>
          </CardTitle>
          <CardDescription>
            {reset ? copy.doneHint : copy.description}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {error && (
            <div
              role="alert"
              className="flex items-center gap-2.5 rounded-md border border-destructive-solid/20 bg-destructive-solid/10 p-3 text-sm text-destructive"
            >
              <WarningCircle className="h-4 w-4 shrink-0" />
              <span>{error}</span>
            </div>
          )}
          {!reset && !token && (
            <p role="alert" className="text-sm text-destructive">
              {t('resetPassword.missingToken')}
            </p>
          )}
          {!reset && token && (
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="space-y-1.5">
                <Label htmlFor="new-password">
                  {t('account:password.new')}
                </Label>
                <PasswordInput
                  id="new-password"
                  toggleLabel={t('account:password.newToggle')}
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                  autoComplete="new-password"
                  minLength={MIN_PASSWORD_LENGTH}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="confirm-password">
                  {t('account:password.confirm')}
                </Label>
                <PasswordInput
                  id="confirm-password"
                  toggleLabel={t('account:password.confirmToggle')}
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  autoComplete="new-password"
                  minLength={MIN_PASSWORD_LENGTH}
                  required
                />
              </div>
              <Button type="submit" className="w-full" disabled={busy}>
                {busy ? copy.submitting : copy.submit}
              </Button>
            </form>
          )}
          <Button
            asChild
            className="w-full"
            variant={reset ? 'default' : 'outline'}
          >
            <Link to="/login">{t('continueToSignIn')}</Link>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
