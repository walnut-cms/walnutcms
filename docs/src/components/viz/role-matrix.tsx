import { Check } from 'lucide-react';
import { BarChart } from './charts';
import { Figure } from './flow';

// Mirrors permissionCatalog and defaultRolePermissions in
// internal/middleware/rbac.go. These are seed defaults: a live instance can edit
// every role except super_admin.
const roles: { key: string; label: string }[] = [
  { key: 'super_admin', label: 'Super admin' },
  { key: 'admin', label: 'Admin' },
  { key: 'editor', label: 'Editor' },
  { key: 'author', label: 'Author' },
  { key: 'viewer', label: 'Viewer' },
];

const catalog: { resource: string; permissions: [key: string, label: string][] }[] = [
  { resource: 'Content types', permissions: [['content_types:view', 'View'], ['content_types:manage', 'Manage']] },
  {
    resource: 'Content',
    permissions: [
      ['content:view', 'View'], ['content:create', 'Create'], ['content:edit', 'Edit'],
      ['content:delete', 'Delete'], ['content:delete_in_use', 'Delete when in use'],
      ['content:publish', 'Publish'], ['content:archive', 'Archive'],
    ],
  },
  { resource: 'Taxonomies', permissions: [['taxonomies:view', 'View'], ['taxonomies:manage', 'Manage']] },
  { resource: 'Workflows', permissions: [['workflows:view', 'View'], ['workflows:manage', 'Manage']] },
  {
    resource: 'Assets',
    permissions: [
      ['assets:view', 'View'], ['assets:upload', 'Upload'], ['assets:delete', 'Delete'],
      ['assets:delete_in_use', 'Delete when in use'],
    ],
  },
  { resource: 'Users', permissions: [['users:view', 'View'], ['users:manage', 'Manage'], ['users:assign_roles', 'Assign roles']] },
  { resource: 'Sites', permissions: [['sites:view', 'View'], ['sites:manage', 'Manage']] },
  { resource: 'Settings', permissions: [['settings:view', 'View'], ['settings:manage', 'Manage']] },
  { resource: 'Forms', permissions: [['forms:view', 'View'], ['forms:manage', 'Manage']] },
  {
    resource: 'Webhooks',
    permissions: [
      ['webhooks:view', 'View'], ['webhooks:manage', 'Manage'], ['webhooks:view_payloads', 'View payloads'],
      ['webhooks:replay', 'Replay deliveries'], ['webhooks:rotate_secret', 'Rotate secrets'],
    ],
  },
  { resource: 'Audit', permissions: [['audit:view_own', 'View own'], ['audit:view_all', 'View all']] },
  { resource: 'Analytics', permissions: [['analytics:view', 'View']] },
  { resource: 'AI agents', permissions: [['agents:connect', 'Connect AI apps']] },
];

const allKeys = catalog.flatMap((group) => group.permissions.map(([key]) => key));
const without = (...excluded: string[]) => allKeys.filter((key) => !excluded.includes(key));

const grants: Record<string, string[]> = {
  super_admin: allKeys,
  admin: without(
    'users:assign_roles', 'sites:manage', 'webhooks:view', 'webhooks:manage',
    'webhooks:view_payloads', 'webhooks:replay', 'webhooks:rotate_secret',
  ),
  editor: [
    'content_types:view', 'content:view', 'content:create', 'content:edit', 'content:publish', 'content:archive',
    'taxonomies:view', 'taxonomies:manage', 'workflows:view', 'assets:view', 'assets:upload', 'sites:view',
    'forms:view', 'forms:manage', 'audit:view_own', 'agents:connect',
  ],
  author: [
    'content_types:view', 'content:view', 'content:create', 'content:edit', 'taxonomies:view', 'workflows:view',
    'assets:view', 'assets:upload', 'sites:view', 'forms:view', 'audit:view_own', 'agents:connect',
  ],
  viewer: [
    'content_types:view', 'content:view', 'taxonomies:view', 'workflows:view', 'assets:view', 'sites:view',
    'forms:view', 'audit:view_own', 'agents:connect',
  ],
};

export function RolePermissionCounts() {
  return (
    <BarChart
      title={`Default permissions per role, out of ${allKeys.length}`}
      labelWidth={90}
      rows={roles.map((role) => ({
        label: role.label,
        value: grants[role.key].length,
      }))}
    />
  );
}

function getMatrixText() {
  const row = (cells: string[]) => `| ${cells.join(' | ')} |`;
  return [
    row(['Permission', 'Key', ...roles.map((role) => role.label)]),
    row(Array(roles.length + 2).fill('---')),
    ...catalog.flatMap(({ resource, permissions }) =>
      permissions.map(([key, label]) =>
        row([`${resource}: ${label}`, `\`${key}\``, ...roles.map((role) => (grants[role.key].includes(key) ? 'Yes' : 'No'))]),
      ),
    ),
    '',
    'Seed defaults for the system roles. Administrators can edit every role except `super_admin`.',
  ].join('\n');
}

export function RoleMatrix() {
  return (
    <Figure
      title="Default permissions by role"
      text={getMatrixText()}
      caption={
        <>
          Seed defaults for the system roles. Administrators can edit every role except{' '}
          <code>super_admin</code> from <strong>Roles &amp; permissions</strong>.
        </>
      }
    >
      {/* relative keeps the absolutely positioned sr-only text inside the scroller. */}
      <div className="relative overflow-x-auto">
        <table className="w-full min-w-[560px] border-collapse text-xs">
          <thead>
            <tr>
              <th scope="col" className="px-2 py-2 text-left font-medium text-(--viz-muted)">
                Permission
              </th>
              {roles.map((role) => (
                <th key={role.key} scope="col" className="w-24 whitespace-nowrap px-1 py-2 text-center font-medium text-fd-foreground">
                  {role.label}
                </th>
              ))}
            </tr>
          </thead>
          {catalog.map((group) => (
            <tbody key={group.resource}>
              <tr>
                <th
                  scope="colgroup"
                  colSpan={roles.length + 1}
                  className="border-t px-2 pb-1 pt-3 text-left text-xs font-medium text-fd-foreground"
                >
                  {group.resource}
                </th>
              </tr>
              {group.permissions.map(([key, label]) => (
                <tr key={key} className="hover:bg-fd-accent/40">
                  <th scope="row" className="px-2 py-1 text-left font-normal text-(--viz-muted)">
                    <span className="sr-only">{group.resource}: </span>
                    {label}
                  </th>
                  {roles.map((role) => {
                    const granted = grants[role.key].includes(key);
                    return (
                      <td key={role.key} className="px-1 py-1 text-center">
                        {granted ? (
                          <Check aria-hidden="true" strokeWidth={2.5} className="inline-block size-3.5 text-(--viz-accent)" />
                        ) : (
                          <span className="inline-block h-px w-2.5 bg-fd-muted-foreground/50 align-middle" />
                        )}
                        <span className="sr-only">{granted ? 'Yes' : 'No'}</span>
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          ))}
        </table>
      </div>
    </Figure>
  );
}
