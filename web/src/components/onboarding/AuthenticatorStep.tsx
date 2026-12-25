import {
  CircleNotch,
  DeviceMobile,
  Key,
  ShieldCheck,
} from '@phosphor-icons/react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import {
  AuthenticatorScanFields,
  canConfirmSetupCode,
  RecoveryCodesPanel,
  type TwoFactorEnrollmentFlow,
} from '@/components/account/TwoFactorEnrollment';
import { Button } from '@/components/ui/button';
import {
  OnboardingStep,
  StepActions,
  type StepDirection,
} from './OnboardingShell';

/**
 * Authenticator enrollment as onboarding steps rather than a dialog: an intro,
 * the QR scan, then the recovery codes. The flow's `onFinished` runs once the
 * codes are saved.
 */
export function AuthenticatorStep({
  flow,
  direction,
  title,
  description,
  eyebrow,
  secondaryAction,
}: {
  flow: TwoFactorEnrollmentFlow;
  direction?: StepDirection;
  title: ReactNode;
  description: ReactNode;
  eyebrow?: ReactNode;
  /** Shown under the start button, such as "Skip for now". */
  secondaryAction?: ReactNode;
}) {
  const { t } = useTranslation(['auth', 'account']);
  const { enrollment, recoveryCodes, codesSaved, beginSetup, confirmSetup } =
    flow;

  if (recoveryCodes.length > 0) {
    return (
      <OnboardingStep
        key="codes"
        icon={<Key />}
        title={t('account:twoFactor.saveCodesTitle')}
        description={t('authenticator.codesDescription')}
      >
        <RecoveryCodesPanel flow={flow} />
        <StepActions>
          <Button disabled={!codesSaved} onClick={flow.close}>
            {t('authenticator.continue')}
          </Button>
        </StepActions>
      </OnboardingStep>
    );
  }

  if (enrollment) {
    return (
      <OnboardingStep
        key="scan"
        icon={<DeviceMobile />}
        title={t('authenticator.scanTitle')}
        description={t('authenticator.scanDescription')}
      >
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (canConfirmSetupCode(flow)) confirmSetup.mutate();
          }}
        >
          <AuthenticatorScanFields flow={flow} />
          <StepActions onBack={flow.close}>
            <Button type="submit" disabled={!canConfirmSetupCode(flow)}>
              {confirmSetup.isPending && (
                <CircleNotch className="animate-spin" />
              )}
              {confirmSetup.isPending
                ? t('account:twoFactor.verifying')
                : t('account:twoFactor.verifyEnable')}
            </Button>
          </StepActions>
        </form>
      </OnboardingStep>
    );
  }

  return (
    <OnboardingStep
      key="intro"
      direction={direction}
      icon={<ShieldCheck />}
      eyebrow={eyebrow}
      title={title}
      description={description}
    >
      <p className="text-sm text-muted-foreground">{t('authenticator.apps')}</p>
      <StepActions>
        <Button
          onClick={() => beginSetup.mutate()}
          disabled={beginSetup.isPending}
        >
          {beginSetup.isPending && <CircleNotch className="animate-spin" />}
          {beginSetup.isPending
            ? t('authenticator.starting')
            : t('authenticator.start')}
        </Button>
        {secondaryAction}
      </StepActions>
    </OnboardingStep>
  );
}
