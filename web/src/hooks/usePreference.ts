import { useCallback, useState } from 'react';

/** A device-local UI choice. Restricted storage must never block a screen. */
export function usePreference<T extends string>(
  key: string,
  choices: readonly T[],
  fallback: T,
) {
  const [value, setValue] = useState<T>(() => {
    try {
      const stored = localStorage.getItem(key);
      return choices.find((choice) => choice === stored) ?? fallback;
    } catch {
      return fallback;
    }
  });
  const update = useCallback(
    (next: T) => {
      setValue(next);
      try {
        localStorage.setItem(key, next);
      } catch {
        /* session only */
      }
    },
    [key],
  );
  return [value, update] as const;
}

const FLAG_CHOICES = ['true', 'false'] as const;

export function useFlagPreference(key: string, fallback: boolean) {
  const [value, setValue] = usePreference(
    key,
    FLAG_CHOICES,
    fallback ? 'true' : 'false',
  );
  const update = useCallback(
    (next: boolean) => setValue(next ? 'true' : 'false'),
    [setValue],
  );
  return [value === 'true', update] as const;
}
