import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { PasswordChangeForm } from '@/components/account/PasswordChangeForm';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { useAuth } from '@/contexts/AuthContext';

export function ChangePassword() {
  const { t } = useTranslation(['auth', 'account']);
  const navigate = useNavigate();
  const { logout, user } = useAuth();

  return (
    <div className="flex min-h-screen items-center justify-center bg-sidebar px-4 py-12 sm:px-6">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle>{t('changePassword.title')}</CardTitle>
          <CardDescription>
            {user?.name
              ? t('changePassword.descriptionNamed', { name: user.name })
              : t('changePassword.description')}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <PasswordChangeForm
            submitLabel={t('account:password.update')}
            onSuccess={() => navigate('/', { replace: true })}
          />
          <Button
            type="button"
            variant="outline"
            className="w-full"
            onClick={() =>
              void logout().then(() => navigate('/login', { replace: true }))
            }
          >
            {t('session.signOut')}
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
