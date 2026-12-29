import { i18n } from '@/i18n';
import { formatList, formatLocale, sentenceCase } from '@/lib/format';
import type { AuditLog } from './api';

export const AUDIT_ACTIONS = [
  'create',
  'update',
  'delete',
  'publish',
  'unpublish',
  'archive',
  'restore',
  'approve',
  'reject',
  'transition',
  'login',
  'logout',
  'login_failed',
  'password_change',
  'reauthenticate',
  'revoke',
  'pause',
  'resume',
  'rotate_secret',
  'test',
  'view_payload',
  'replay',
  'preview',
  'export_responses',
] as const;

export const AUDIT_ENTITY_TYPES = [
  'content',
  'content_type',
  'taxonomy',
  'taxonomy_term',
  'asset',
  'asset_folder',
  'form',
  'form_response',
  'role',
  'user',
  'user_site_role',
  'setting',
  'site',
  'site_locale',
  'site_api_key',
  'webhook',
  'webhook_delivery',
  'backup',
  'plugin',
  'plugin_services',
  'password_reset_link',
  'system_update',
] as const;

/**
 * Looks up a catalog key built from a server token, such as an audit action.
 * Tokens the catalog does not know yet fall back to `undefined`, so callers
 * can show the token itself instead of a missing-key placeholder.
 */
const translate = i18n.t as unknown as (
  key: string,
  options?: Record<string, unknown>,
) => string;

function lookup(
  key: string,
  options?: Record<string, unknown>,
): string | undefined {
  return i18n.exists(key) ? translate(key, options) : undefined;
}

type AuditValues = Record<string, unknown>;

function values(value: AuditLog['old_values']): AuditValues {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? value
    : {};
}

function stringValue(value: unknown): string | undefined {
  if (typeof value === 'string' && value.trim()) return value.trim();
  if (typeof value === 'number') return String(value);
  return undefined;
}

function labelValue(log: AuditLog): string | undefined {
  const current = values(log.new_values);
  const previous = values(log.old_values);
  for (const key of [
    'title',
    'name',
    'email',
    'key',
    'slug',
    'key_prefix',
    'locale',
  ]) {
    const label = stringValue(current[key]) ?? stringValue(previous[key]);
    if (label) return label;
  }
  return undefined;
}

function titleCaseValue(value: unknown): string | undefined {
  const text = stringValue(value);
  return text ? humanizeAuditToken(text) : undefined;
}

function humanizeAuditToken(value: string): string {
  return sentenceCase(value);
}

export function auditActorName(log: AuditLog): string {
  return log.user?.name || log.user?.email || i18n.t('audit:system');
}

export function auditActorInitial(log: AuditLog): string {
  return auditActorName(log).slice(0, 1).toUpperCase();
}

export function auditActionLabel(action: string): string {
  return lookup(`audit:actions.${action}`) ?? humanizeAuditToken(action);
}

export function auditEntityLabel(entityType: string): string {
  return (
    lookup(`audit:entities.${entityType}`) ?? humanizeAuditToken(entityType)
  );
}

/** The entity type as it reads inside a sentence, such as `asset folder`. */
function auditEntityNoun(entityType: string): string {
  return (
    lookup(`audit:entityNouns.${entityType}`) ??
    humanizeAuditToken(entityType).toLowerCase()
  );
}

function withLabel(entity: string, label: string | undefined): string {
  return label ? i18n.t('audit:target', { entity, label }) : entity;
}

export function auditTargetLabel(log: AuditLog): string {
  return withLabel(auditEntityLabel(log.entity_type), labelValue(log));
}

/**
 * The event as it reads after the actor's name, e.g. `Maya created asset`.
 * Every description starts with a verb, so only its first letter changes.
 */
export function auditEventPredicate(log: AuditLog): string {
  const description = auditEventDescription(log);
  return (
    description.charAt(0).toLocaleLowerCase(formatLocale()) +
    description.slice(1)
  );
}

export function auditEventDescription(log: AuditLog): string {
  const current = values(log.new_values);
  const failed = current.succeeded === false;
  const target = withLabel(auditEntityNoun(log.entity_type), labelValue(log));

  if (failed) {
    return (
      lookup(`audit:failed.${log.action}`, { target }) ??
      i18n.t('audit:failedGeneric', {
        action: humanizeAuditToken(log.action).toLowerCase(),
        target,
      })
    );
  }

  if (log.action === 'login_failed') {
    const email = stringValue(current.email);
    if (email) return i18n.t('audit:loginFailedFor', { email });
  }
  const standalone = lookup(`audit:standalone.${log.action}`);
  if (standalone) return standalone;

  return (
    lookup(`audit:events.${log.action}`, { target }) ??
    i18n.t('audit:eventGeneric', {
      action: humanizeAuditToken(log.action),
      target,
    })
  );
}

function change(previous?: string, current?: string): string {
  return previous && current
    ? i18n.t('audit:details.change', { from: previous, to: current })
    : (current ?? previous ?? '');
}

export function auditEventDetails(log: AuditLog): string | undefined {
  const previous = values(log.old_values);
  const current = values(log.new_values);
  const details: string[] = [];
  const method = stringValue(current.method);
  const path = stringValue(current.path);
  const requestStatus = stringValue(current.status);

  const previousRole = titleCaseValue(previous.role);
  const currentRole = titleCaseValue(current.role);
  if (previousRole || currentRole) {
    details.push(
      i18n.t('audit:details.role', {
        value: change(previousRole, currentRole),
      }),
    );
  }

  const previousStatus = titleCaseValue(previous.status);
  const currentStatus = titleCaseValue(current.status);
  if (
    !method &&
    (previousStatus || currentStatus) &&
    previousStatus !== currentStatus
  ) {
    details.push(
      i18n.t('audit:details.status', {
        value: change(previousStatus, currentStatus),
      }),
    );
  }

  if (Array.isArray(current.permissions)) {
    details.push(
      i18n.t('audit:details.permissions', {
        count: current.permissions.length,
      }),
    );
  }

  if (Array.isArray(current.entity_ids) && current.entity_ids.length > 0) {
    details.push(
      i18n.t('audit:details.ids', { value: current.entity_ids.join(', ') }),
    );
  }

  if (Array.isArray(current.columns) && current.columns.length > 0) {
    details.push(
      i18n.t('audit:details.columns', { value: formatList(current.columns) }),
    );
  }

  const eventType = titleCaseValue(current.event_type);
  if (eventType)
    details.push(i18n.t('audit:details.event', { value: eventType }));

  const reason = stringValue(current.reason);
  if (reason) details.push(i18n.t('audit:details.reason', { value: reason }));

  if (method && path) {
    const request = `${method.toUpperCase()} ${path}`;
    details.push(
      requestStatus
        ? i18n.t('audit:details.requestStatus', {
            request,
            status: requestStatus,
          })
        : request,
    );
  }

  return details.length > 0 ? details.join(' · ') : undefined;
}
