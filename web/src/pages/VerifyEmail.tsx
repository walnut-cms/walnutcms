import { useState } from 'react';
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
import { useAuth } from '@/contexts/AuthContext';
import { errorMessage } from '@/lib/utils';

export function VerifyEmail() {
  const { t } = useTranslation('auth');
  const [searchParams, setSearchParams] = useSearchParams();
  const { verifyEmail } = useAuth();
  const [busy, setBusy] = useState(false);
  const [verified, setVerified] = useState(false);
  const [error, setError] = useState('');
  const token = searchParams.get('token') ?? '';

  async function verify() {
    setBusy(true);
    setError('');
    try {
      await verifyEmail(token);
      setVerified(true);
      setSearchParams({}, { replace: true });
    } catch (failure) {
      setError(errorMessage(failure, t('verifyEmail.failed')));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-sidebar px-4 py-12 sm:px-6">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle>
            <h1>
              {verified ? t('verifyEmail.verified') : t('verifyEmail.title')}
            </h1>
          </CardTitle>
          <CardDescription>
            {verified
              ? t('verifyEmail.verifiedHint')
              : t('verifyEmail.description')}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          {!verified && !token && (
            <p role="alert" className="text-sm text-destructive">
              {t('verifyEmail.missingToken')}
            </p>
          )}
          {!verified && token && (
            <Button
              className="w-full"
              disabled={busy}
              onClick={() => void verify()}
            >
              {busy ? t('verifyEmail.verifying') : t('verifyEmail.verify')}
            </Button>
          )}
          <Button
            asChild
            className="w-full"
            variant={verified ? 'default' : 'outline'}
          >
            <Link to="/login">{t('continueToSignIn')}</Link>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
