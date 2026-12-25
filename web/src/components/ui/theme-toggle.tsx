import { Moon, Sun } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { useTheme } from '@/contexts/ThemeContext';
import { Button } from './button';
import { IconSwap } from './icon-swap';

export function ThemeToggle() {
  const { t } = useTranslation();
  const { resolvedTheme, setTheme } = useTheme();
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      aria-label={t('theme.toggle')}
      onClick={() => setTheme(resolvedTheme === 'dark' ? 'light' : 'dark')}
    >
      <IconSwap id={resolvedTheme}>
        {resolvedTheme === 'dark' ? <Sun /> : <Moon />}
      </IconSwap>
    </Button>
  );
}
