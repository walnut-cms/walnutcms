const ACCENTED: Record<string, string> = {
  a: 'á',
  b: 'ƀ',
  c: 'ç',
  d: 'ð',
  e: 'é',
  f: 'ƒ',
  g: 'ĝ',
  h: 'ĥ',
  i: 'í',
  j: 'ĵ',
  k: 'ķ',
  l: 'ļ',
  m: 'ɱ',
  n: 'ñ',
  o: 'ó',
  p: 'þ',
  q: 'ǫ',
  r: 'ŕ',
  s: 'š',
  t: 'ţ',
  u: 'ú',
  v: 'ṽ',
  w: 'ŵ',
  x: 'ẋ',
  y: 'ý',
  z: 'ž',
  A: 'Á',
  B: 'Ɓ',
  C: 'Ç',
  D: 'Ð',
  E: 'É',
  F: 'Ƒ',
  G: 'Ĝ',
  H: 'Ĥ',
  I: 'Í',
  J: 'Ĵ',
  K: 'Ķ',
  L: 'Ļ',
  M: 'Ṁ',
  N: 'Ñ',
  O: 'Ó',
  P: 'Þ',
  Q: 'Ǫ',
  R: 'Ŕ',
  S: 'Š',
  T: 'Ţ',
  U: 'Ú',
  V: 'Ṽ',
  W: 'Ŵ',
  X: 'Ẋ',
  Y: 'Ý',
  Z: 'Ž',
};

// Interpolations ({{name}}), nested keys ($t(key)) and markup (<1>, <browse>)
// are left exactly as written, or i18next could no longer fill them.
const PROTECTED = /(\{\{[^}]*\}\}|\$t\([^)]*\)|<\/?[a-zA-Z0-9]+\s*\/?>)/;

/**
 * English made to look foreign: accented letters and about a third more
 * length, inside brackets so clipped text is easy to spot.
 */
export function pseudoize(text: string): string {
  const parts = text.split(PROTECTED);
  let letters = 0;
  const accented = parts
    .map((part, index) => {
      if (index % 2 === 1) return part;
      return [...part]
        .map((char) => {
          const replaced = ACCENTED[char];
          if (replaced) letters += 1;
          return replaced ?? char;
        })
        .join('');
    })
    .join('');
  const padding = '~'.repeat(Math.ceil(letters / 3));
  return `[${accented}${padding ? ` ${padding}` : ''}]`;
}

/** Applies pseudoize to every string of a catalog, keeping its shape. */
export function pseudoizeCatalog(catalog: unknown): unknown {
  if (typeof catalog === 'string') return pseudoize(catalog);
  if (Array.isArray(catalog)) return catalog.map(pseudoizeCatalog);
  if (catalog && typeof catalog === 'object') {
    return Object.fromEntries(
      Object.entries(catalog).map(([key, value]) => [
        key,
        pseudoizeCatalog(value),
      ]),
    );
  }
  return catalog;
}
