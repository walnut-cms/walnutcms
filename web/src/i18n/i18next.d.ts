// Types every translation key against the English catalogs, so a typo or
// a key missing from English fails the type check instead of rendering raw.

import type account from '@/locales/en/account.json';
import type ai from '@/locales/en/ai.json';
import type assets from '@/locales/en/assets.json';
import type audit from '@/locales/en/audit.json';
import type auth from '@/locales/en/auth.json';
import type common from '@/locales/en/common.json';
import type content from '@/locales/en/content.json';
import type contentTypes from '@/locales/en/contentTypes.json';
import type dashboard from '@/locales/en/dashboard.json';
import type errors from '@/locales/en/errors.json';
import type forms from '@/locales/en/forms.json';
import type plugins from '@/locales/en/plugins.json';
import type settings from '@/locales/en/settings.json';
import type sites from '@/locales/en/sites.json';
import type taxonomies from '@/locales/en/taxonomies.json';
import type users from '@/locales/en/users.json';
import type webhooks from '@/locales/en/webhooks.json';
import type workflows from '@/locales/en/workflows.json';

declare module 'i18next' {
  interface CustomTypeOptions {
    defaultNS: 'common';
    returnNull: false;
    resources: {
      common: typeof common;
      errors: typeof errors;
      auth: typeof auth;
      account: typeof account;
      dashboard: typeof dashboard;
      content: typeof content;
      contentTypes: typeof contentTypes;
      taxonomies: typeof taxonomies;
      assets: typeof assets;
      forms: typeof forms;
      sites: typeof sites;
      settings: typeof settings;
      users: typeof users;
      plugins: typeof plugins;
      webhooks: typeof webhooks;
      workflows: typeof workflows;
      audit: typeof audit;
      ai: typeof ai;
    };
  }
}
