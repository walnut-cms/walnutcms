import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';

type UseUnsavedChangesGuardOptions = {
  isDirty: boolean;
  message?: string;
};

/**
 * Warns before leaving a page with unsaved edits.
 * - Tab close / refresh: browser beforeunload prompt
 * - In-app link clicks and guarded navigations: AlertDialog
 * - Browser back: native confirm (popstate must be decided synchronously)
 *
 * The two warning surfaces are deliberate: browser back cannot show the
 * async AlertDialog because a popstate handler must respond synchronously.
 *
 * Known limitation: the guard pushes one history entry per dirty session
 * and cannot remove it when the form is saved or a leave is confirmed via
 * the dialog, so the back button can require one extra press afterwards.
 * Migrating the app to a data router (createBrowserRouter) would allow
 * useBlocker to unify in-app navigation behind the AlertDialog and drop the
 * history manipulation entirely.
 */
export function useUnsavedChangesGuard({
  isDirty,
  message,
}: UseUnsavedChangesGuardOptions) {
  const navigate = useNavigate();
  const [dialogOpen, setDialogOpen] = useState(false);
  const pendingActionRef = useRef<(() => void) | null>(null);
  const isDirtyRef = useRef(isDirty);

  useEffect(() => {
    isDirtyRef.current = isDirty;
  }, [isDirty]);

  useEffect(() => {
    if (!isDirty) return;

    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };

    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [isDirty]);

  const requestLeave = useCallback((action: () => void) => {
    if (!isDirtyRef.current) {
      action();
      return;
    }
    pendingActionRef.current = action;
    setDialogOpen(true);
  }, []);

  useEffect(() => {
    if (!isDirty) return;

    const onDocumentClick = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0) return;
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
        return;
      }

      const target = event.target as HTMLElement | null;
      const anchor = target?.closest?.('a[href]') as HTMLAnchorElement | null;
      if (!anchor) return;
      if (anchor.target === '_blank' || anchor.hasAttribute('download')) return;

      const href = anchor.getAttribute('href');
      if (!href || href.startsWith('#')) return;

      let nextUrl: URL;
      try {
        nextUrl = new URL(href, window.location.origin);
      } catch {
        return;
      }

      if (nextUrl.origin !== window.location.origin) return;
      if (
        nextUrl.pathname === window.location.pathname &&
        nextUrl.search === window.location.search
      ) {
        return;
      }

      event.preventDefault();
      event.stopPropagation();

      const to = `${nextUrl.pathname}${nextUrl.search}${nextUrl.hash}`;
      requestLeave(() => navigate(to));
    };

    document.addEventListener('click', onDocumentClick, true);
    return () => document.removeEventListener('click', onDocumentClick, true);
  }, [isDirty, navigate, requestLeave]);

  // Push the guard history entry once per dirty session; canceled back
  // navigations re-push inside onPopState.
  const guardPushedRef = useRef(false);
  const bypassNextPopStateRef = useRef(false);

  useEffect(() => {
    if (!isDirty) {
      guardPushedRef.current = false;
      bypassNextPopStateRef.current = false;
      return;
    }

    const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
    if (!guardPushedRef.current) {
      window.history.pushState({ __unsavedGuard: true }, '', current);
      guardPushedRef.current = true;
    }

    const onPopState = () => {
      if (bypassNextPopStateRef.current) {
        bypassNextPopStateRef.current = false;
        return;
      }

      if (!isDirtyRef.current) return;

      if (window.confirm(message)) {
        guardPushedRef.current = false;
        bypassNextPopStateRef.current = true;
        window.history.back();
        return;
      }

      window.history.pushState({ __unsavedGuard: true }, '', current);
    };

    window.addEventListener('popstate', onPopState);
    return () => {
      window.removeEventListener('popstate', onPopState);
    };
  }, [isDirty, message]);

  const handleDialogOpenChange = (open: boolean) => {
    setDialogOpen(open);
    if (!open) {
      pendingActionRef.current = null;
    }
  };

  const confirmLeave = () => {
    const action = pendingActionRef.current;
    pendingActionRef.current = null;
    setDialogOpen(false);
    action?.();
  };

  const { t } = useTranslation();
  const dialog = (
    <AlertDialog open={dialogOpen} onOpenChange={handleDialogOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('leaveGuard.title')}</AlertDialogTitle>
          <AlertDialogDescription>
            {message ?? t('leaveGuard.description')}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('leaveGuard.keep')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={confirmLeave}>
            {t('leaveGuard.leave')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );

  return { requestLeave, dialog };
}
