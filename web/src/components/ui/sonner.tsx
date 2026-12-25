import {
  CheckCircle,
  CircleNotch,
  Info,
  Warning,
  XCircle,
} from '@phosphor-icons/react';
import { Toaster as Sonner, type ToasterProps } from 'sonner';
import { useTheme } from '@/contexts/ThemeContext';

const Toaster = ({ ...props }: ToasterProps) => {
  const { resolvedTheme } = useTheme();

  return (
    <Sonner
      theme={resolvedTheme}
      className="toaster group"
      icons={{
        success: <CheckCircle className="size-4" />,
        info: <Info className="size-4" />,
        warning: <Warning className="size-4" />,
        error: <XCircle className="size-4" />,
        loading: <CircleNotch className="size-4 animate-spin" />,
      }}
      style={
        {
          '--normal-bg': 'var(--popover)',
          '--normal-text': 'var(--popover-foreground)',
          '--normal-border': 'var(--border)',
          '--border-radius': '0.625rem',
        } as React.CSSProperties
      }
      {...props}
    />
  );
};

export { Toaster };
