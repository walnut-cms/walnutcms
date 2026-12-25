import { SignOut } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Navigate, useNavigate } from 'react-router';
import { useTwoFactorEnrollment } from '@/components/account/TwoFactorEnrollment';
import { AuthenticatorStep } from '@/components/onboarding/AuthenticatorStep';
import { OnboardingShell } from '@/components/onboarding/OnboardingShell';
import { Button } from '@/components/ui/button';
import { needsTwoFactorSetup, useAuth } from '@/contexts/AuthContext';

/**
 * Shown instead of the admin when the instance requires two-factor
 * authentication for this account and it has none yet.
 */
export function TwoFactorSetup() {
  const { t } = useTranslation('auth');
  const navigate = useNavigate();
  const { logout, user } = useAuth();
  const enrollment = useTwoFactorEnrollment({
    onFinished: () => navigate('/', { replace: true }),
  });
  // A refresh during the flow reports the account as enrolled once the code
  // is confirmed. Stay until the recovery codes are dismissed; leaving then is
  // what onFinished does.
  const flowInProgress =
    enrollment.enrollment !== null || enrollment.recoveryCodes.length > 0;

  if (!needsTwoFactorSetup(user) && !flowInProgress) {
    return <Navigate to="/" replace />;
  }

  return (
    <OnboardingShell
      actions={
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() =>
            void logout().then(() => navigate('/login', { replace: true }))
          }
        >
          <SignOut />
          {t('session.signOut')}
        </Button>
      }
    >
      <AuthenticatorStep
        flow={enrollment}
        title={t('twoFactorSetup.title')}
        description={
          user?.name
            ? t('twoFactorSetup.descriptionNamed', { name: user.name })
            : t('twoFactorSetup.description')
        }
      />
    </OnboardingShell>
  );
}
