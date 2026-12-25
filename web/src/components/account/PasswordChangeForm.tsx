import { WarningCircle } from '@phosphor-icons/react';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { PasswordInput } from '@/components/ui/password-input';
import { useAuth } from '@/contexts/AuthContext';
import { meetsPasswordLength, PASSWORD_MIN_LENGTH } from '@/lib/passwordPolicy';
import { errorMessage } from '@/lib/utils';

export function PasswordChangeForm({
  onSuccess,
  submitLabel,
}: {
  onSuccess?: () => void;
  submitLabel?: string;
}) {
  const { t } = useTranslation('account');
  const { changePassword } = useAuth();
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [error, setError] = useState('');
  const [isLoading, setIsLoading] = useState(false);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setError('');
    if (!currentPassword || !newPassword || !confirmPassword) {
      setError(t('password.allRequired'));
      return;
    }
    if (!meetsPasswordLength(newPassword)) {
      setError(t('password.tooShort', { count: PASSWORD_MIN_LENGTH }));
      return;
    }
    if (newPassword !== confirmPassword) {
      setError(t('password.mismatch'));
      return;
    }
    setIsLoading(true);
    try {
      const applied = await changePassword(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      if (applied) onSuccess?.();
    } catch (err) {
      setError(errorMessage(err, t('password.updateFailed')));
    } finally {
      setIsLoading(false);
    }
  };

  const passwordField = (
    id: string,
    label: string,
    toggleLabel: string,
    value: string,
    onChange: (value: string) => void,
    autoComplete: 'current-password' | 'new-password',
  ) => (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <PasswordInput
        id={id}
        toggleLabel={toggleLabel}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        autoComplete={autoComplete}
        minLength={
          autoComplete === 'new-password' ? PASSWORD_MIN_LENGTH : undefined
        }
        required
      />
    </div>
  );

  return (
    <form onSubmit={handleSubmit} className="max-w-md space-y-4">
      {error && (
        <div className="flex items-center gap-2.5 rounded-md border border-destructive-solid/20 bg-destructive-solid/10 p-3 text-sm text-destructive">
          <WarningCircle className="h-4 w-4 shrink-0" />
          <span>{error}</span>
        </div>
      )}
      {passwordField(
        'current-password',
        t('password.current'),
        t('password.currentToggle'),
        currentPassword,
        setCurrentPassword,
        'current-password',
      )}
      {passwordField(
        'new-password',
        t('password.new'),
        t('password.newToggle'),
        newPassword,
        setNewPassword,
        'new-password',
      )}
      {passwordField(
        'confirm-password',
        t('password.confirm'),
        t('password.confirmToggle'),
        confirmPassword,
        setConfirmPassword,
        'new-password',
      )}
      <div className="flex justify-end">
        <Button type="submit" disabled={isLoading}>
          {isLoading
            ? t('password.updating')
            : (submitLabel ?? t('password.update'))}
        </Button>
      </div>
    </form>
  );
}
