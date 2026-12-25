import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { api } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

/** Confirms the signed-in user's password (or 2FA code) before the API
 * retries a sensitive request. Remount it per prompt to reset its form. */
export function ReauthenticationDialog({
  open,
  twoFactorEnabled,
  onResolve,
}: {
  open: boolean;
  twoFactorEnabled: boolean;
  onResolve: (confirmed: boolean) => void;
}) {
  const { t } = useTranslation(['account', 'common']);
  const [credential, setCredential] = useState('');
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);

  const submit = async () => {
    if (!credential) {
      setError(
        twoFactorEnabled
          ? t('reauth.codeRequired')
          : t('reauth.passwordRequired'),
      );
      return;
    }
    setPending(true);
    setError('');
    try {
      await api.post(
        '/auth/reauthenticate',
        twoFactorEnabled ? { code: credential } : { password: credential },
      );
      onResolve(true);
    } catch (submitError) {
      setPending(false);
      setError(errorMessage(submitError, t('reauth.failed')));
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !pending) onResolve(false);
      }}
    >
      <DialogContent showCloseButton={!pending}>
        <DialogHeader>
          <DialogTitle>{t('reauth.title')}</DialogTitle>
          <DialogDescription>
            {twoFactorEnabled
              ? t('reauth.codeDescription')
              : t('reauth.passwordDescription')}
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <div className="space-y-2">
            <Label htmlFor="reauth-credential">
              {twoFactorEnabled
                ? t('reauth.codeLabel')
                : t('reauth.passwordLabel')}
            </Label>
            <Input
              id="reauth-credential"
              type={twoFactorEnabled ? 'text' : 'password'}
              inputMode={twoFactorEnabled ? 'numeric' : undefined}
              autoComplete={
                twoFactorEnabled ? 'one-time-code' : 'current-password'
              }
              value={credential}
              onChange={(event) => setCredential(event.target.value)}
              disabled={pending}
              autoFocus
            />
            {error && <p className="text-sm text-destructive">{error}</p>}
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={pending}
              onClick={() => onResolve(false)}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button type="submit" disabled={pending}>
              {pending ? t('reauth.confirming') : t('reauth.confirm')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
