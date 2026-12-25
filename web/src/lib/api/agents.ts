// AI app connections over MCP: the consent screen and connected-app lists.

export type AgentScopeKey =
  | 'content:read'
  | 'schema:read'
  | 'assets:read'
  | 'content:write'
  | 'assets:write'
  | 'content:transition'
  | 'content:publish';

export interface AgentScope {
  key: AgentScopeKey;
  label: string;
  description: string;
}

/** A site the signed-in user may connect, with the scopes their role allows. */
export interface AgentSiteOption {
  id: string;
  name: string;
  role: string;
  scopes: AgentScopeKey[];
  /** The site lets AI apps publish and the role can publish. */
  publish_allowed: boolean;
}

export interface AgentAuthorization {
  id: string;
  client_name: string;
  client_id: string;
  client_host: string;
  client_uri?: string;
  redirect_host: string;
  requested_scopes: AgentScopeKey[];
  expires_at: string;
  scopes: AgentScope[];
  sites: AgentSiteOption[];
}

export interface AgentRedirect {
  redirect_url: string;
}

/** A site of a connection, with the permissions granted there. */
export interface AgentConnectionSite {
  id: string;
  name: string;
  scopes: AgentScopeKey[];
}

export interface AgentConnection {
  id: string;
  client_name: string;
  client_host: string;
  /** Every permission granted on any of the connection's sites. */
  scopes: AgentScopeKey[];
  sites: AgentConnectionSite[];
  user_id: string;
  user_email?: string;
  created_at: string;
  last_used_at?: string;
  expires_at: string;
  revoked_at?: string;
  revoked_reason?: string;
}
