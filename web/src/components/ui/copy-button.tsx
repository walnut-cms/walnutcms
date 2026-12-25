import { Check, Copy } from '@phosphor-icons/react';
import { type ComponentProps, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from './button';
import { IconSwap } from './icon-swap';

const COPIED_FEEDBACK_MS = 1600;

/**
 * Copies `value` and swaps its icon for a tick for a moment. Shows a toast
 * only when `successMessage` is given.
 */
export function CopyButton({
  value,
  label,
  showLabel = false,
  successMessage,
  variant = 'outline',
  size = showLabel ? 'sm' : 'icon',
  ...props
}: Omit<ComponentProps<typeof Button>, 'onClick' | 'children'> & {
  value: string;
  /** Accessible name, e.g. "Copy setup command". */
  label: string;
  showLabel?: boolean;
  successMessage?: string;
}) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), COPIED_FEEDBACK_MS);
    return () => window.clearTimeout(timer);
  }, [copied]);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      if (successMessage) toast.success(successMessage);
    } catch {
      toast.error(t('copy.failed'));
    }
  };

  return (
    <Button
      type="button"
      variant={variant}
      size={size}
      aria-label={label}
      onClick={() => void copy()}
      {...props}
    >
      <IconSwap id={copied ? 'copied' : 'copy'}>
        {copied ? <Check className="text-success" /> : <Copy />}
      </IconSwap>
      {showLabel && label}
    </Button>
  );
}
