import { useSettingsDrafts } from '@/components/settings/settingsForm';

/** The draft keys for a group of site fields, as the section nav lists them. */
export function siteDraftKeys(group: string, fields: readonly string[]) {
  return fields.map((field) => `${group}.${field}`);
}

/**
 * Edits a group of one site's fields that a card saves together. Edits are
 * kept as page drafts, so they survive switching sections and the nav can
 * mark them. Render it inside a `SettingsDraftProvider` keyed by the site.
 */
export function useSiteDraft<T extends Record<string, unknown>>(
  group: string,
  saved: T,
) {
  const { drafts, setDraft, clearDrafts } = useSettingsDrafts();
  const fields = Object.keys(saved) as (keyof T & string)[];
  const keyOf = (field: string) => `${group}.${field}`;

  const values = { ...saved };
  const dirtyFields: (keyof T & string)[] = [];
  for (const field of fields) {
    const key = keyOf(field);
    if (key in drafts) {
      values[field] = drafts[key] as T[typeof field];
      dirtyFields.push(field);
    }
  }

  return {
    values,
    dirty: dirtyFields.length > 0,
    dirtyFields,
    set: <K extends keyof T & string>(field: K, value: T[K]) =>
      setDraft(keyOf(field), value, saved[field]),
    /** Sets several fields at once. */
    patch: (patch: Partial<T>) => {
      for (const field of Object.keys(patch) as (keyof T & string)[]) {
        setDraft(keyOf(field), patch[field], saved[field]);
      }
    },
    reset: () => clearDrafts(fields.map(keyOf)),
  };
}
