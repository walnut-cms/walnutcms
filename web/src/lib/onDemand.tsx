import {
  type ComponentType,
  type ReactNode,
  useEffect,
  useEffectEvent,
  useState,
} from 'react';
import { toast } from 'sonner';
import { i18n } from '@/i18n';

type DialogProps = { open?: boolean; onOpenChange?: (open: boolean) => void };

/**
 * A component whose code is downloaded the first time it is shown, for heavy
 * UI behind a click. A dialog counts as shown once its `open` prop is true.
 *
 * Unlike `React.lazy`, a failed download never throws: with no boundary to
 * catch it, that would unmount an editor holding unsaved work. The user is
 * told instead, and opening it again tries again.
 */
export function onDemand<P extends object>(
  load: () => Promise<ComponentType<P>>,
  placeholder: ReactNode = null,
): ComponentType<P> {
  let loaded: ComponentType<P> | null = null;

  // biome-ignore lint/correctness/noComponentHookFactories: called once per component, at module level
  return function OnDemand(props: P) {
    const { open = true, onOpenChange } = props as DialogProps;
    const [Component, setComponent] = useState(() => loaded);
    const needed = open && !Component;

    const fail = useEffectEvent(() => {
      toast.error(i18n.t('errors:loadFailed'));
      onOpenChange?.(false);
    });

    useEffect(() => {
      if (!needed) return;
      let active = true;
      load().then(
        (component) => {
          loaded = component;
          if (active) setComponent(() => component);
        },
        () => {
          if (active) fail();
        },
      );
      return () => {
        active = false;
      };
    }, [needed]);

    if (Component) return <Component {...props} />;
    return open ? placeholder : null;
  };
}
