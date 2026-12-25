import { act, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ThemeProvider, useTheme } from './ThemeContext';

function ThemeProbe() {
  const { theme, resolvedTheme, setTheme } = useTheme();
  return (
    <div>
      <span>{`${theme}:${resolvedTheme}`}</span>
      <button type="button" onClick={() => setTheme('light')}>
        Light
      </button>
      <button type="button" onClick={() => setTheme('dark')}>
        Dark
      </button>
      <button type="button" onClick={() => setTheme('system')}>
        System
      </button>
    </div>
  );
}

describe('ThemeProvider', () => {
  it('resolves and applies the stored theme synchronously', () => {
    localStorage.setItem('cms_theme', 'light');

    render(
      <ThemeProvider>
        <ThemeProbe />
      </ThemeProvider>,
    );

    expect(screen.getByText('light:light')).toBeInTheDocument();
    expect(document.documentElement).toHaveClass('light');
  });

  it('persists explicit choices and restores system mode', () => {
    render(
      <ThemeProvider>
        <ThemeProbe />
      </ThemeProvider>,
    );

    act(() => screen.getByRole('button', { name: 'Light' }).click());
    expect(localStorage.getItem('cms_theme')).toBe('light');
    expect(screen.getByText('light:light')).toBeInTheDocument();

    act(() => screen.getByRole('button', { name: 'Dark' }).click());
    expect(document.documentElement).toHaveClass('dark');

    act(() => screen.getByRole('button', { name: 'System' }).click());
    expect(localStorage.getItem('cms_theme')).toBe('system');
    expect(screen.getByText('system:dark')).toBeInTheDocument();
  });
});
