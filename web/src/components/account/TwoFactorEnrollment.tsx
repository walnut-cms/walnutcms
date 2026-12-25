import { Copy, DownloadSimple } from '@phosphor-icons/react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { CopyButton } from '@/components/ui/copy-button';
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
import { useAuth } from '@/contexts/AuthContext';
import { api } from '@/lib/api';
import { announceSessionChange } from '@/lib/sessionBroadcast';
import { errorMessage } from '@/lib/utils';

export interface TwoFactorStatus {
  enabled: boolean;
  enabled_at?: string;
  recovery_codes_remaining: number;
}

interface TOTPEnrollment {
  enrollment_token: string;
  otpauth_uri: string;
  qr_code_data_url: string;
  manual_key: string;
  expires_at: string;
}

interface RecoveryCodesResponse {
  recovery_codes: string[];
}

/**
 * The authenticator setup flow: start enrollment, confirm a code, then show
 * the one-time recovery codes. Render `TwoFactorEnrollmentDialog` with the
 * returned value to show the flow.
 */
export function useTwoFactorEnrollment({
  onFinished,
}: {
  /** Called when the person closes the dialog after saving their codes. */
  onFinished?: () => void;
} = {}) {
  const { t } = useTranslation('account');
  const queryClient = useQueryClient();
  const { refreshUser } = useAuth();
  const [enrollment, setEnrollment] = useState<TOTPEnrollment | null>(null);
  const [setupCode, setSetupCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [codesSaved, setCodesSaved] = useState(false);
  const [enabledByFlow, setEnabledByFlow] = useState(false);

  const beginSetup = useMutation({
    mutationFn: () =>
      api.post<TOTPEnrollment>('/auth/two-factor/totp/setup', {}),
    onSuccess: (nextEnrollment) => {
      setEnrollment(nextEnrollment);
      setSetupCode('');
      setRecoveryCodes([]);
      setCodesSaved(false);
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const confirmSetup = useMutation({
    mutationFn: () =>
      api.post<RecoveryCodesResponse & { enabled: boolean; replaced: boolean }>(
        '/auth/two-factor/totp/confirm',
        {
          enrollment_token: enrollment?.enrollment_token,
          code: setupCode,
        },
      ),
    onSuccess: async (result) => {
      setRecoveryCodes(result.recovery_codes);
      setEnabledByFlow(true);
      await queryClient.invalidateQueries({ queryKey: ['two-factor-status'] });
      await queryClient.invalidateQueries({ queryKey: ['device-sessions'] });
      toast.success(
        result.replaced ? t('twoFactor.replaced') : t('twoFactor.enabled'),
      );
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const regenerateCodes = useMutation({
    mutationFn: () =>
      api.post<RecoveryCodesResponse>('/auth/two-factor/recovery-codes', {}),
    onSuccess: (result) => {
      setEnrollment(null);
      setRecoveryCodes(result.recovery_codes);
      setCodesSaved(false);
      queryClient.invalidateQueries({ queryKey: ['two-factor-status'] });
      toast.success(t('twoFactor.codesRegenerated'));
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const close = () => {
    const finished = enabledByFlow;
    setEnrollment(null);
    setRecoveryCodes([]);
    setSetupCode('');
    setCodesSaved(false);
    setEnabledByFlow(false);
    // The account state changes only once the codes are saved, so a gate
    // that depends on it does not unmount the dialog mid-flow. Other tabs
    // re-read the account too, so a required-enrollment gate open there
    // clears as well.
    if (finished) {
      announceSessionChange();
      void refreshUser()
        .catch(() => undefined)
        .then(() => onFinished?.());
    }
  };

  return {
    enrollment,
    setupCode,
    setSetupCode,
    recoveryCodes,
    codesSaved,
    setCodesSaved,
    beginSetup,
    confirmSetup,
    regenerateCodes,
    close,
  };
}

export type TwoFactorEnrollmentFlow = ReturnType<typeof useTwoFactorEnrollment>;

/** True when the flow can confirm the code the person typed. */
export function canConfirmSetupCode(flow: TwoFactorEnrollmentFlow) {
  return flow.setupCode.trim().length === 6 && !flow.confirmSetup.isPending;
}

/**
 * The QR code, manual key, and code field of an in-progress enrollment.
 * Render it inside a form whose submit calls `flow.confirmSetup.mutate()`.
 */
export function AuthenticatorScanFields({
  flow,
}: {
  flow: TwoFactorEnrollmentFlow;
}) {
  const { t } = useTranslation('account');
  const { enrollment, setupCode, setSetupCode } = flow;
  if (!enrollment) return null;
  return (
    <div className="space-y-4">
      <div className="flex justify-center">
        <img
          src={enrollment.qr_code_data_url}
          alt={t('twoFactor.qrAlt')}
          className="size-52 rounded-lg border bg-white p-2"
        />
      </div>
      <div className="space-y-1.5">
        <Label>{t('twoFactor.manualKey')}</Label>
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 break-all rounded-md bg-muted px-3 py-2 font-mono text-xs">
            {enrollment.manual_key}
          </code>
          <CopyButton
            value={enrollment.manual_key}
            label={t('twoFactor.copyManualKey')}
            successMessage={t('twoFactor.manualKeyCopied')}
          />
        </div>
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="setup-code">{t('twoFactor.code')}</Label>
        <Input
          id="setup-code"
          value={setupCode}
          onChange={(event) =>
            setSetupCode(event.target.value.replace(/\D/g, '').slice(0, 6))
          }
          inputMode="numeric"
          autoComplete="one-time-code"
          placeholder="123456"
          className="font-mono tracking-[0.3em]"
          autoFocus
        />
      </div>
    </div>
  );
}

/**
 * The one-time recovery codes, with copy and download, and the confirmation
 * that they were saved.
 */
export function RecoveryCodesPanel({
  flow,
}: {
  flow: TwoFactorEnrollmentFlow;
}) {
  const { t } = useTranslation('account');
  const { recoveryCodes, codesSaved, setCodesSaved } = flow;

  const downloadCodes = () => {
    const blob = new Blob(
      [
        `${t('twoFactor.codesFileTitle')}\n\n`,
        ...recoveryCodes.map((code) => `${code}\n`),
        `\n${t('twoFactor.codesFileNote')}\n`,
      ],
      { type: 'text/plain' },
    );
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = 'walnutcms-recovery-codes.txt';
    link.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-2 rounded-lg border bg-muted/30 p-4 font-mono text-xs">
        {recoveryCodes.map((code) => (
          <span key={code}>{code}</span>
        ))}
      </div>
      <div className="flex gap-2">
        <CopyAllCodesButton codes={recoveryCodes} />
        <Button type="button" variant="outline" onClick={downloadCodes}>
          <DownloadSimple className="h-4 w-4" />
          {t('twoFactor.download')}
        </Button>
      </div>
      <div className="flex items-start gap-2">
        <Checkbox
          id="codes-saved"
          checked={codesSaved}
          onCheckedChange={(checked) => setCodesSaved(checked === true)}
        />
        <Label htmlFor="codes-saved" className="leading-5">
          {t('twoFactor.codesSaved')}
        </Label>
      </div>
    </div>
  );
}

function CopyAllCodesButton({ codes }: { codes: string[] }) {
  const { t } = useTranslation('account');
  const copyCodes = async () => {
    await navigator.clipboard.writeText(codes.join('\n'));
    toast.success(t('twoFactor.codesCopied'));
  };
  return (
    <Button type="button" variant="outline" onClick={() => void copyCodes()}>
      <Copy className="h-4 w-4" />
      {t('twoFactor.copyAll')}
    </Button>
  );
}

export function TwoFactorEnrollmentDialog({
  flow,
}: {
  flow: TwoFactorEnrollmentFlow;
}) {
  const { t } = useTranslation(['account', 'common']);
  const { enrollment, recoveryCodes, codesSaved, confirmSetup, close } = flow;

  return (
    <Dialog
      open={!!enrollment || recoveryCodes.length > 0}
      onOpenChange={(open) => {
        if (!open && (recoveryCodes.length === 0 || codesSaved)) close();
      }}
    >
      <DialogContent>
        {recoveryCodes.length > 0 ? (
          <>
            <DialogHeader>
              <DialogTitle>{t('twoFactor.saveCodesTitle')}</DialogTitle>
              <DialogDescription>
                {t('twoFactor.saveCodesDescription')}
              </DialogDescription>
            </DialogHeader>
            <RecoveryCodesPanel flow={flow} />
            <DialogFooter>
              <Button disabled={!codesSaved} onClick={close}>
                {t('twoFactor.finish')}
              </Button>
            </DialogFooter>
          </>
        ) : enrollment ? (
          <form
            className="grid gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              if (canConfirmSetupCode(flow)) confirmSetup.mutate();
            }}
          >
            <DialogHeader>
              <DialogTitle>{t('twoFactor.setupTitle')}</DialogTitle>
              <DialogDescription>
                {t('twoFactor.setupDescription')}
              </DialogDescription>
            </DialogHeader>
            <AuthenticatorScanFields flow={flow} />
            <DialogFooter>
              <Button type="button" variant="outline" onClick={close}>
                {t('common:actions.cancel')}
              </Button>
              <Button type="submit" disabled={!canConfirmSetupCode(flow)}>
                {confirmSetup.isPending
                  ? t('twoFactor.verifying')
                  : t('twoFactor.verifyEnable')}
              </Button>
            </DialogFooter>
          </form>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
