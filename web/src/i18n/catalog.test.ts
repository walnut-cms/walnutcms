import { describe, expect, it } from 'vitest';
import { NAMESPACES } from '@/i18n';

type Catalog = { [key: string]: string | Catalog };

const english = import.meta.glob<{ default: Catalog }>('../locales/en/*.json', {
  eager: true,
});

// Trans parses its markup as HTML, where these elements never have content:
// `<link>Create one</link>` renders an empty link followed by loose text.
const VOID_ELEMENTS = new Set([
  'area',
  'base',
  'br',
  'col',
  'embed',
  'hr',
  'img',
  'input',
  'link',
  'meta',
  'param',
  'source',
  'track',
  'wbr',
]);

function entries(catalog: Catalog, prefix = ''): [string, string][] {
  return Object.entries(catalog).flatMap(([key, value]) =>
    typeof value === 'string'
      ? [[`${prefix}${key}`, value] as [string, string]]
      : entries(value, `${prefix}${key}.`),
  );
}

const catalogs = Object.entries(english).map(([path, module]) => ({
  namespace: path.replace(/^.*\/(\w+)\.json$/, '$1'),
  strings: entries(module.default),
}));

describe('English catalog', () => {
  it('has a file for every namespace', () => {
    expect(catalogs.map((catalog) => catalog.namespace).sort()).toEqual(
      [...NAMESPACES].sort(),
    );
  });

  it('never names a Trans placeholder after a void HTML element', () => {
    const offenders = catalogs.flatMap(({ namespace, strings }) =>
      strings
        .filter(([, value]) =>
          [...value.matchAll(/<(\w+)>/g)].some(([, tag]) =>
            VOID_ELEMENTS.has(tag.toLowerCase()),
          ),
        )
        .map(([key]) => `${namespace}:${key}`),
    );
    expect(offenders).toEqual([]);
  });

  it('pairs every singular plural form with an "other" form', () => {
    const missing = catalogs.flatMap(({ namespace, strings }) => {
      const keys = new Set(strings.map(([key]) => key));
      return strings
        .filter(([key]) => key.endsWith('_one'))
        .map(([key]) => key.replace(/_one$/, '_other'))
        .filter((other) => !keys.has(other))
        .map((other) => `${namespace}:${other}`);
    });
    expect(missing).toEqual([]);
  });
});
