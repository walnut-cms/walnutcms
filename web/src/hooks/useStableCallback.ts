import { useCallback, useLayoutEffect, useRef } from 'react';

/**
 * Returns a function whose identity never changes but that always calls the
 * latest `callback`. Use it for event handlers passed to memoized children or
 * to long-lived listeners, so they do not re-render or re-subscribe whenever
 * the handler's closure changes. Do not call the result during render.
 */
export function useStableCallback<Args extends unknown[], Result>(
  callback: (...args: Args) => Result,
): (...args: Args) => Result {
  const latest = useRef(callback);
  useLayoutEffect(() => {
    latest.current = callback;
  });
  return useCallback((...args: Args) => latest.current(...args), []);
}
