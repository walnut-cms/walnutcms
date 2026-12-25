import i18n, { type BackendModule, type ResourceKey } from 'i18next';
import { initReactI18next } from 'react-i18next';
import auth from '../locales/en/auth.json';
import common from '../locales/en/common.json';
import errors from '../locales/en/errors.json';
import {
  DEFAULT_UI_LOCALE,
  PSEUDO_LOCALE,
  resolveUILocale,
  supportedLanguages,
} from './locales';
import { pseudoizeCatalog } from './pseudo';

/**
 * Catalog namespaces, one per area of the dashboard. `common`, `errors` and
 * `auth` load before the first render, and every page needs them. The others
 * load with the page that uses them.
 */
export const NAMESPACES = [
  'common',
  'errors',
  'auth',
  'account',
  'dashboard',
  'content',
  'contentTypes',
  'taxonomies',
  'assets',
  'forms',
  'sites',
  'settings',
  'users',
  'plugins',
  'webhooks',
  'workflows',
  'audit',
  'ai',
] as const;

export type Namespace = (typeof NAMESPACES)[number];

type CatalogModule = { default: ResourceKey };

// The English shared catalogs ship with the app itself, so the first render
// waits for no request. Every language falls back to English, so all of them
// need these.
const sharedEnglish: Record<string, ResourceKey> = { common, errors, auth };

// Every other catalog file becomes its own chunk, fetched the first time a
// page asks for its namespace.
const catalogs = import.meta.glob<CatalogModule>([
  '../locales/*/*.json',
  '!../locales/en/{common,errors,auth}.json',
]);

function catalogPath(language: string, namespace: string) {
  return `../locales/${language}/${namespace}.json`;
}

const lazyCatalogs: BackendModule = {
  type: 'backend',
  init() {},
  read(language, namespace, callback) {
    const pseudo = language === PSEUDO_LOCALE;
    if (pseudo && sharedEnglish[namespace]) {
      callback(null, pseudoizeCatalog(sharedEnglish[namespace]) as ResourceKey);
      return;
    }
    const load =
      catalogs[catalogPath(pseudo ? DEFAULT_UI_LOCALE : language, namespace)];
    if (!load) {
      // A language that lacks a namespace falls back to English for it.
      callback(null, {});
      return;
    }
    load().then(
      (module) =>
        callback(
          null,
          pseudo
            ? (pseudoizeCatalog(module.default) as ResourceKey)
            : module.default,
        ),
      (error: unknown) => callback(error as Error, null),
    );
  },
};

/** Keeps `<html lang>` and `dir` on the language being shown. */
function syncDocumentLanguage(language: string) {
  if (typeof document === 'undefined') return;
  const locale = resolveUILocale(language);
  document.documentElement.lang = locale.code;
  document.documentElement.dir = locale.dir;
}

const sharedOptions = {
  fallbackLng: DEFAULT_UI_LOCALE,
  supportedLngs: supportedLanguages(),
  defaultNS: 'common',
  ns: Object.keys(sharedEnglish),
  // Codes such as pt-BR are their own catalogs; never load a bare "pt".
  load: 'currentOnly' as const,
  // React escapes text already.
  interpolation: { escapeValue: false },
  returnNull: false,
};

/**
 * Starts i18next with lazily loaded catalogs and waits for the shared
 * namespaces, so the shell renders translated from its first frame.
 */
export async function initI18n(language: string) {
  i18n.on('languageChanged', syncDocumentLanguage);
  await i18n
    .use(lazyCatalogs)
    .use(initReactI18next)
    .init({
      ...sharedOptions,
      lng: resolveUILocale(language).code,
      resources: { [DEFAULT_UI_LOCALE]: sharedEnglish },
      // The rest still come from lazyCatalogs.
      partialBundledLanguages: true,
      react: { useSuspense: true },
    });
  syncDocumentLanguage(i18n.language);
  return i18n;
}

/**
 * Starts i18next with every English catalog in memory, for tests: nothing
 * suspends, and text assertions read the English strings.
 */
export function initI18nForTests() {
  const eager = import.meta.glob<CatalogModule>('../locales/en/*.json', {
    eager: true,
  });
  const resources: Record<string, ResourceKey> = {};
  for (const [path, module] of Object.entries(eager)) {
    const namespace = path.slice(path.lastIndexOf('/') + 1, -'.json'.length);
    resources[namespace] = module.default;
  }
  void i18n.use(initReactI18next).init({
    ...sharedOptions,
    ns: Object.keys(resources),
    lng: DEFAULT_UI_LOCALE,
    resources: { [DEFAULT_UI_LOCALE]: resources },
    initAsync: false,
    react: { useSuspense: false },
  });
  return i18n;
}

/** Switches the dashboard language, loading its catalogs first. */
export function changeUILanguage(language: string) {
  const next = resolveUILocale(language).code;
  if (i18n.language === next) return Promise.resolve();
  return i18n.changeLanguage(next).then(() => undefined);
}

export { i18n };
