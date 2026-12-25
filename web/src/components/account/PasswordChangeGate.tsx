import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Navigate, useLocation } from 'react-router';
import { FullScreenLoader } from '@/components/ui/full-screen-loader';
import { useAuth } from '@/contexts/AuthContext';

export function PasswordChangeGate({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const { user, isLoading } = useAuth();
  const location = useLocation();
  if (isLoading) return <FullScreenLoader label={t('loading')} />;
  if (
    user?.password_change?.pending &&
    location.pathname !== '/verify-password-change'
  ) {
    return <Navigate to="/verify-password-change" replace />;
  }
  return <>{children}</>;
}
