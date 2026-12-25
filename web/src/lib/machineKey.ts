/**
 * Machine keys name things in stored JSON and URLs: content types, fields,
 * blocks, and form fields. The server accepts lowercase letters, numbers, and
 * underscores only.
 */
export const MACHINE_KEY_PATTERN = /^[a-z0-9_]+$/;
export const MAX_KEY_LENGTH = 64;

export function isMachineKey(value: string): boolean {
  return MACHINE_KEY_PATTERN.test(value);
}

/** Turns a label into a machine key: "Hero image" becomes `hero_image`. */
export function slugifyKey(label: string): string {
  return label
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .slice(0, MAX_KEY_LENGTH);
}

/** Adds `_2`, `_3`, … until the key is not one of `taken`. */
export function dedupeKey(key: string, taken: Set<string>): string {
  if (!key || !taken.has(key)) return key;
  let suffix = 2;
  while (true) {
    const suffixText = `_${suffix}`;
    const candidate = `${key.slice(0, MAX_KEY_LENGTH - suffixText.length)}${suffixText}`;
    if (!taken.has(candidate)) return candidate;
    suffix += 1;
  }
}
