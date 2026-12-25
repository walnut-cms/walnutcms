export interface Asset {
  id: string;
  site_id: string;
  filename: string;
  storage_key: string;
  url: string;
  mime_type: string;
  size_bytes: number;
  width: number | null;
  height: number | null;
  is_animated?: boolean;
  transformable?: boolean;
  transform_block_reason?:
    | 'animated'
    | 'pixel_limit'
    | 'not_image'
    | 'unsupported'
    | null;
  thumbnail?: AssetRendition | null;
  variants?: Record<string, AssetRendition>;
  alt_text: string;
  caption?: string;
  uploaded_by: string;
  uploader_id?: string;
  folder_id?: string | null;
  created_at: string;
  /** Custom variants waiting for the server renderer, keyed by name. */
  render_jobs?: Record<string, AssetRenderJob>;
}

/** A variant the server renders because the browser could not. */
export interface AssetRenderJob {
  status: 'pending' | 'failed';
  /** False when a failed render has exhausted its attempts. */
  retrying: boolean;
  transform: AssetTransform;
  updated_at: string;
}

/** True while the server is still working on any of the asset's variants. */
export function hasActiveRenderJobs(asset: Asset) {
  return Object.values(asset.render_jobs ?? {}).some(
    (job) => job.status === 'pending' || job.retrying,
  );
}

export interface AssetTransform {
  crop?: { x: number; y: number; width: number; height: number };
  width?: number;
  height?: number;
  rotation?: 0 | 90 | 180 | 270;
  flip_horizontal?: boolean;
  flip_vertical?: boolean;
}

export interface AssetRendition {
  id: string;
  name: string;
  url: string;
  mime_type: string;
  size_bytes: number;
  width: number;
  height: number;
  transform: AssetTransform;
  created_at: string;
  updated_at: string;
}

export interface AssetFolder {
  id: string;
  site_id: string;
  name: string;
  parent_id: string | null;
  created_at: string;
}

export interface AssetStats {
  total: number;
  total_bytes: number;
  types: {
    image: number;
    document: number;
  };
  /** Direct (non-recursive) asset counts; folder_id null = top level. */
  folders: { folder_id: string | null; count: number }[];
}
