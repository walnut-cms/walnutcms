import { i18n } from '@/i18n';
import { sentenceCase } from '@/lib/format';

/** The built-in roles. Labels follow the dashboard language. */
export const USER_ROLES = {
  super_admin: {
    get label() {
      return i18n.t('common:roles.super_admin');
    },
  },
  admin: {
    get label() {
      return i18n.t('common:roles.admin');
    },
  },
  editor: {
    get label() {
      return i18n.t('common:roles.editor');
    },
  },
  author: {
    get label() {
      return i18n.t('common:roles.author');
    },
  },
  viewer: {
    get label() {
      return i18n.t('common:roles.viewer');
    },
  },
} as const;

/**
 * A role's display label: the translated name of a built-in role, or the key
 * in sentence case for a custom role the caller has no name for.
 */
export function roleLabel(key: string): string {
  return USER_ROLES[key as keyof typeof USER_ROLES]?.label ?? sentenceCase(key);
}
