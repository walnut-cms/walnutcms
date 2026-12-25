import { useEffect, useState } from 'react';

/**
 * Measures where a sticky element ends once it is stuck: its computed `top`
 * plus its rendered height. Content that should stick directly beneath it
 * (for example an editor toolbar under a page action bar) can use the result
 * as its own `top` offset. Returns 0 until an element is attached.
 */
export function useStickyOffset<T extends HTMLElement>() {
  const [element, setElement] = useState<T | null>(null);
  const [offset, setOffset] = useState(0);

  useEffect(() => {
    if (!element) return;

    const measure = () => {
      const top = Number.parseFloat(getComputedStyle(element).top) || 0;
      setOffset(Math.round(top + element.getBoundingClientRect().height));
    };

    measure();
    if (typeof ResizeObserver === 'undefined') return;
    // Width changes cover breakpoint switches, which also change `top`.
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [element]);

  return { ref: setElement, offset };
}
