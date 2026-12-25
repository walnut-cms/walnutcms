import {
  ArrowsClockwise,
  ClockCounterClockwise,
  CloudArrowUp,
  Code,
  LockKey,
  Robot,
  SlidersHorizontal,
  UploadSimple,
  UserPlus,
} from '@phosphor-icons/react';
import type { ComponentType } from 'react';
import { i18n } from '@/i18n';
import { AccessSettingsSection } from './AccessSettingsSection';
import { AIAppsSettingsSection } from './AIAppsSettingsSection';
import { API_MODE_DRAFT_KEY, APISettingsSection } from './APISettingsSection';
import { BackupSettings } from './BackupSettings';
import {
  GeneralSettingsSection,
  UploadSettingsSection,
} from './GeneralSettingsSection';
import { RetentionSettingsSection } from './RetentionSettingsSection';
import type { NavSection } from './SectionNav';
import { SecuritySettingsSection } from './SecuritySettingsSection';
import { SystemUpdateSettings } from './SystemUpdateSettings';

export interface SettingsSection extends NavSection {
  component: ComponentType;
  superAdminOnly?: boolean;
}

/** Every settings section, in nav order. Groups follow first appearance. */
export const SETTINGS_SECTIONS: readonly SettingsSection[] = [
  {
    id: 'general',
    get label() {
      return i18n.t('settings:sections.general.label');
    },
    get group() {
      return i18n.t('settings:groups.workspace');
    },
    icon: SlidersHorizontal,
    component: GeneralSettingsSection,
    draftKeys: ['site_name'],
  },
  {
    id: 'uploads',
    get label() {
      return i18n.t('settings:sections.uploads.label');
    },
    get description() {
      return i18n.t('settings:sections.uploads.description');
    },
    get group() {
      return i18n.t('settings:groups.workspace');
    },
    icon: UploadSimple,
    component: UploadSettingsSection,
    draftKeys: ['max_upload_size_mb'],
  },
  {
    id: 'access',
    get label() {
      return i18n.t('settings:sections.access.label');
    },
    get description() {
      return i18n.t('settings:sections.access.description');
    },
    get group() {
      return i18n.t('settings:groups.people');
    },
    icon: UserPlus,
    component: AccessSettingsSection,
    draftKeys: [
      'registration_enabled',
      'require_email_verification',
      'require_admin_approval',
      'default_user_role',
      'restrict_users_to_single_site',
    ],
  },
  {
    id: 'security',
    get label() {
      return i18n.t('settings:sections.security.label');
    },
    get description() {
      return i18n.t('settings:sections.security.description');
    },
    get group() {
      return i18n.t('settings:groups.people');
    },
    icon: LockKey,
    component: SecuritySettingsSection,
    draftKeys: ['session_lifetime_days', 'two_factor_requirement'],
  },
  {
    id: 'api',
    get label() {
      return i18n.t('settings:sections.api.label');
    },
    get description() {
      return i18n.t('settings:sections.api.description');
    },
    get group() {
      return i18n.t('settings:groups.developers');
    },
    icon: Code,
    component: APISettingsSection,
    draftKeys: ['allowed_origins', API_MODE_DRAFT_KEY],
  },
  {
    id: 'ai-apps',
    get label() {
      return i18n.t('settings:sections.aiApps.label');
    },
    get description() {
      return i18n.t('settings:sections.aiApps.description');
    },
    get group() {
      return i18n.t('settings:groups.developers');
    },
    icon: Robot,
    component: AIAppsSettingsSection,
    draftKeys: ['agent_access_enabled'],
  },
  {
    id: 'retention',
    get label() {
      return i18n.t('settings:sections.retention.label');
    },
    get description() {
      return i18n.t('settings:sections.retention.description');
    },
    get group() {
      return i18n.t('settings:groups.data');
    },
    icon: ClockCounterClockwise,
    component: RetentionSettingsSection,
    draftKeys: [
      'audit_log_retention_days',
      'api_usage_retention_days',
      'email_outbox_retention_days',
    ],
  },
  {
    id: 'backups',
    get label() {
      return i18n.t('settings:sections.backups.label');
    },
    get description() {
      return i18n.t('settings:sections.backups.description');
    },
    get group() {
      return i18n.t('settings:groups.data');
    },
    icon: CloudArrowUp,
    component: BackupSettings,
    draftKeys: [],
    superAdminOnly: true,
  },
  {
    id: 'updates',
    get label() {
      return i18n.t('settings:sections.updates.label');
    },
    get description() {
      return i18n.t('settings:sections.updates.description');
    },
    get group() {
      return i18n.t('settings:groups.system');
    },
    icon: ArrowsClockwise,
    component: SystemUpdateSettings,
    draftKeys: [],
    superAdminOnly: true,
  },
];

export function visibleSettingsSections(isSuperAdmin: boolean) {
  return SETTINGS_SECTIONS.filter(
    (section) => !section.superAdminOnly || isSuperAdmin,
  );
}
