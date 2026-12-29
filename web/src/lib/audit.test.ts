import { describe, expect, it } from 'vitest';
import type { AuditLog } from './api';
import {
  auditEventDescription,
  auditEventDetails,
  auditTargetLabel,
} from './audit';

function auditLog(overrides: Partial<AuditLog> = {}): AuditLog {
  return {
    id: 'log-1',
    action: 'create',
    entity_type: 'asset_folder',
    entity_id: 'folder-1',
    created_at: '2026-07-29T00:00:00Z',
    ...overrides,
  };
}

describe('audit event presentation', () => {
  it('describes the action, resource, and recognizable target', () => {
    const log = auditLog({
      new_values: { name: 'Press images' },
    });

    expect(auditEventDescription(log)).toBe(
      'Created asset folder “Press images”',
    );
    expect(auditTargetLabel(log)).toBe('Asset folder “Press images”');
  });

  it('summarizes meaningful before-and-after values', () => {
    const log = auditLog({
      action: 'update',
      entity_type: 'user',
      old_values: { role: 'author' },
      new_values: { role: 'editor' },
    });

    expect(auditEventDescription(log)).toBe('Updated user');
    expect(auditEventDetails(log)).toBe('Role: Author → Editor');
  });

  it('names the form and the columns of an export', () => {
    const log = auditLog({
      action: 'export_responses',
      entity_type: 'form',
      new_values: { name: 'Signup', columns: ['Name', 'Email'] },
    });

    expect(auditEventDescription(log)).toBe(
      'Exported responses of form “Signup”',
    );
    expect(auditEventDetails(log)).toBe('Columns: Name and Email');
  });

  it('makes rejected generic mutations explicit', () => {
    const log = auditLog({
      action: 'update',
      entity_type: 'site',
      new_values: {
        method: 'PUT',
        path: '/api/admin/sites-management/site-1',
        status: 400,
        succeeded: false,
      },
    });

    expect(auditEventDescription(log)).toBe('Failed to update site');
    expect(auditEventDetails(log)).toBe(
      'PUT /api/admin/sites-management/site-1 · HTTP 400',
    );
  });

  it('lists the records a bulk change touched', () => {
    const log = auditLog({
      action: 'update',
      entity_type: 'asset',
      entity_id: '',
      new_values: { entity_ids: ['asset-1', 'asset-2'] },
    });

    expect(auditEventDetails(log)).toBe('IDs: asset-1, asset-2');
  });

  it('uses natural language for authentication events', () => {
    expect(
      auditEventDescription(auditLog({ action: 'login', entity_type: 'user' })),
    ).toBe('Signed in');
  });
});
