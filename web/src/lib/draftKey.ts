const DRAFT_KEY = Symbol('draft-key');

/**
 * Adds a UI-only identity that survives object spreads but is omitted by JSON
 * serialization. Use it for editable draft rows whose persisted fields can all
 * change while the user is typing.
 */
export function withDraftKey<T extends object>(value: T): T {
  const existingKey = Reflect.get(value, DRAFT_KEY);
  return Object.assign(value, {
    [DRAFT_KEY]:
      typeof existingKey === 'string' ? existingKey : crypto.randomUUID(),
  });
}

export function getDraftKey(value: object): string {
  const key = Reflect.get(value, DRAFT_KEY);
  if (typeof key !== 'string') {
    throw new Error('Editable draft row is missing its stable key');
  }
  return key;
}
