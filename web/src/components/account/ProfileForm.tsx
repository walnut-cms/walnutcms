import { useMutation } from '@tanstack/react-query';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import {
  Section,
  SectionContent,
  SectionDescription,
  SectionHeader,
  SectionTitle,
} from '@/components/ui/section';
import { Textarea } from '@/components/ui/textarea';
import { type AuthUser, useAuth } from '@/contexts/AuthContext';
import { api } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

const profileOf = (user: AuthUser) => ({
  name: user.name,
  avatar_url: user.avatar_url ?? '',
  bio: user.bio ?? '',
});

/** What a byline shows readers about the signed-in user. */
export function ProfileForm({ user }: { user: AuthUser }) {
  const { t } = useTranslation(['account', 'common']);
  const { refreshUser } = useAuth();
  const saved = profileOf(user);
  const [profile, setProfile] = useState(saved);
  const change = (patch: Partial<typeof profile>) =>
    setProfile((current) => ({ ...current, ...patch }));
  const isDirty =
    profile.name.trim() !== saved.name ||
    profile.avatar_url.trim() !== saved.avatar_url ||
    profile.bio.trim() !== saved.bio;

  const save = useMutation({
    mutationFn: () => api.patch('/auth/me/profile', profile),
    onSuccess: async () => {
      setProfile(profileOf(await refreshUser()));
      toast.success(t('profile.saved'));
    },
    onError: (error) => toast.error(errorMessage(error, t('profile.failed'))),
  });
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    save.mutate();
  };

  return (
    <Section>
      <SectionHeader>
        <SectionTitle>{t('profile.title')}</SectionTitle>
        <SectionDescription>{t('profile.description')}</SectionDescription>
      </SectionHeader>
      <SectionContent>
        <form onSubmit={submit} className="max-w-md space-y-4">
          <Field id="profile-name" label={t('profile.name')}>
            <Input
              id="profile-name"
              value={profile.name}
              maxLength={200}
              autoComplete="name"
              required
              onChange={(event) => change({ name: event.target.value })}
            />
          </Field>
          <Field
            id="profile-avatar"
            label={t('profile.avatarUrl')}
            hint={t('profile.avatarUrlHint')}
          >
            <Input
              id="profile-avatar"
              type="url"
              value={profile.avatar_url}
              maxLength={2048}
              autoComplete="off"
              placeholder="https://"
              aria-describedby={fieldDescribedBy('profile-avatar', true)}
              onChange={(event) => change({ avatar_url: event.target.value })}
            />
          </Field>
          <Field id="profile-bio" label={t('profile.bio')}>
            <Textarea
              id="profile-bio"
              value={profile.bio}
              maxLength={2000}
              className="min-h-20"
              onChange={(event) => change({ bio: event.target.value })}
            />
          </Field>
          <div className="flex justify-end">
            <Button type="submit" disabled={!isDirty || save.isPending}>
              {save.isPending ? t('common:actions.saving') : t('profile.save')}
            </Button>
          </div>
        </form>
      </SectionContent>
    </Section>
  );
}
