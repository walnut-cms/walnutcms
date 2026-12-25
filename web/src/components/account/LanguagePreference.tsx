import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  Section,
  SectionContent,
  SectionDescription,
  SectionHeader,
  SectionTitle,
} from '@/components/ui/section';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { useAuth } from '@/contexts/AuthContext';
import { changeUILanguage } from '@/i18n';
import {
  DEFAULT_UI_LOCALE,
  PSEUDO_LOCALE,
  PSEUDO_LOCALE_ENABLED,
  UI_LOCALES,
} from '@/i18n/locales';
import { api } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

/**
 * The dashboard language of the signed-in user. Only languages the
 * dashboard ships are offered; the pseudo-locale is a development aid.
 */
export function LanguagePreference() {
  const { t } = useTranslation('account');
  const { user, refreshUser } = useAuth();
  const { i18n } = useTranslation();
  const current =
    i18n.language === PSEUDO_LOCALE
      ? PSEUDO_LOCALE
      : user?.ui_locale || DEFAULT_UI_LOCALE;

  const save = useMutation({
    mutationFn: (uiLocale: string) =>
      api.patch('/auth/me/preferences', { ui_locale: uiLocale }),
    onSuccess: async (_, uiLocale) => {
      await refreshUser();
      await changeUILanguage(uiLocale);
      toast.success(t('language.saved'));
    },
    onError: (error) => toast.error(errorMessage(error, t('language.failed'))),
  });

  return (
    <Section>
      <SectionHeader>
        <SectionTitle>{t('language.title')}</SectionTitle>
        <SectionDescription>{t('language.description')}</SectionDescription>
      </SectionHeader>
      <SectionContent>
        <Select
          value={current}
          onValueChange={(value) =>
            // The pseudo-locale is never saved: the server accepts only
            // languages that ship, and it is for spotting missed strings.
            value === PSEUDO_LOCALE
              ? void changeUILanguage(value)
              : save.mutate(value)
          }
          disabled={save.isPending}
        >
          <SelectTrigger
            className="w-full sm:w-64"
            aria-label={t('language.title')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {UI_LOCALES.map((locale) => (
              <SelectItem key={locale.code} value={locale.code}>
                {locale.name}
              </SelectItem>
            ))}
            {PSEUDO_LOCALE_ENABLED && (
              <SelectItem value={PSEUDO_LOCALE}>
                {t('language.pseudo')}
              </SelectItem>
            )}
          </SelectContent>
        </Select>
      </SectionContent>
    </Section>
  );
}
