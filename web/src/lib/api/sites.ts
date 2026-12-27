import type { PluginConfigStatus } from './plugins';
import type { APIMode } from './settings';

/** Where a site keeps its assets. `local` is the server's own filesystem. */
export type StorageProvider = 'r2' | 's3' | 'local';

export interface SiteSummary {
  id: string;
  name: string;
  domain: string;
  description?: string;
  logo_url?: string;
  storage_provider: StorageProvider;
  is_active: boolean;
  /**
   * Global AI plugin runtime health, folded into the sites bootstrap
   * payload. It is a global capability flag, identical on every site row.
   */
  ai_available: boolean;
  /** Effective role and permissions for the current user on this site. */
  role: string;
  permissions: string[];
  created_at: string;
}

export interface Site extends SiteSummary {
  r2_bucket: string;
  r2_endpoint: string;
  r2_public_url: string;
  s3_bucket: string;
  s3_region: string;
  s3_endpoint: string;
  s3_is_private: boolean;
  cloudfront_url: string;
  public_api_base_url: string;
  public_rest_base_url: string;
  public_graphql_url: string;
  api_mode_override?: APIMode | null;
  effective_api_mode: APIMode;
  api_access_mode: 'public' | 'api_key_required';
  /** AI apps connected by members may use this site. */
  agent_access_enabled: boolean;
  /** AI apps may publish and schedule here when the connection and role allow it. */
  agent_publish_enabled: boolean;
  /** Frontend route that starts a preview session. Empty turns preview off. */
  preview_url?: string;
}

/** A site's storage settings as the create and update endpoints take them.
 * Secrets are write-only: the API never returns them. */
export interface SiteStorageFields {
  storage_provider?: StorageProvider;
  r2_bucket?: string;
  r2_access_key?: string;
  r2_secret_key?: string;
  r2_endpoint?: string;
  r2_public_url?: string;
  s3_bucket?: string;
  s3_access_key?: string;
  s3_secret_key?: string;
  s3_region?: string;
  s3_endpoint?: string;
  s3_is_private?: boolean;
  cloudfront_url?: string;
}

/** A partial site update. Only the fields sent are changed. */
export interface UpdateSiteInput extends SiteStorageFields {
  name?: string;
  domain?: string;
  description?: string;
  is_active?: boolean;
  /** An empty string clears the override, so the site inherits the default. */
  api_mode_override?: APIMode | '';
  api_access_mode?: Site['api_access_mode'];
  agent_access_enabled?: boolean;
  agent_publish_enabled?: boolean;
  /** An empty string turns preview off. */
  preview_url?: string;
}

/** How a site sends its form emails. */
export interface SiteEmailSettings {
  /** False while the email plugin is off, when no site sends email. */
  available: boolean;
  use_own: boolean;
  system_from_email: string;
  /** The site's own setup, in the same shape as the email plugin's. */
  config: Record<string, unknown>;
  config_status: PluginConfigStatus;
  /** A form of the site answers visitors automatically. */
  auto_replies: boolean;
  /** Why the site's latest email could not be sent. */
  last_failure?: { message: string; at: string };
}
