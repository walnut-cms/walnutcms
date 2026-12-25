/** An entry that uses an asset or points at another entry. */
export interface UsageEntry {
  id: string;
  type_key: string;
  type_name: string;
  title: string;
  locale: string;
  stage_key: string;
  updated_at: string;
  /** Readers see this use now. */
  is_live: boolean;
  is_archived: boolean;
}

export interface Usage {
  /** The asked-for ids that something uses. */
  used_ids: string[];
  total: number;
  /** The most recently changed entries, up to a limit. */
  entries: UsageEntry[];
}
