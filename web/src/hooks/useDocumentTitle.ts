import { useEffect } from 'react';

/** Sets the browser tab title, and puts the previous one back on unmount. */
export function useDocumentTitle(title: string) {
  // Declared first so it captures the title from before this hook set one.
  useEffect(() => {
    const previous = document.title;
    return () => {
      document.title = previous;
    };
  }, []);
  useEffect(() => {
    document.title = title;
  }, [title]);
}
