import {
  Code,
  EnvelopeSimple,
  Eye,
  HardDrives,
  Key,
  Lightning,
  Robot,
  SlidersHorizontal,
  Translate,
  WarningOctagon,
} from '@phosphor-icons/react';
import type { ComponentType } from 'react';
import { CachePoliciesCard } from '@/components/settings/APICachePolicies';
import type { NavSection } from '@/components/settings/SectionNav';
import { i18n } from '@/i18n';
import type { Site } from '@/lib/api';
import { AGENT_DRAFT_KEYS, SiteAIAppsSection } from './SiteAIAppsSection';
import { SiteAPIKeysSection } from './SiteAPIKeysSection';
import { API_DRAFT_KEYS, SiteAPISection } from './SiteAPISection';
import { SiteDangerSection } from './SiteDangerSection';
import { EMAIL_DRAFT_KEYS, SiteEmailSection } from './SiteEmailSection';
import { GENERAL_DRAFT_KEYS, SiteGeneralSection } from './SiteGeneralSection';
import { SiteLanguagesSection } from './SiteLanguagesSection';
import { PREVIEW_DRAFT_KEYS, SitePreviewSection } from './SitePreviewSection';
import { SiteStorageSection, STORAGE_DRAFT_KEYS } from './SiteStorageSection';

export interface SiteSection extends NavSection {
  component: ComponentType<{ site: Site }>;
}

function SiteCachingSection({ site }: { site: Site }) {
  return (
    <CachePoliciesCard
      siteId={site.id}
      title={i18n.t('sites:caching.title')}
      description={i18n.t('sites:caching.description')}
    />
  );
}

/** Every section of a site's page, in nav order: /sites/:id/{id}. */
export const SITE_SECTIONS: readonly SiteSection[] = [
  {
    id: 'general',
    get label() {
      return i18n.t('sites:sections.general.label');
    },
    get description() {
      return i18n.t('sites:sections.general.description');
    },
    get group() {
      return i18n.t('sites:groups.site');
    },
    icon: SlidersHorizontal,
    component: SiteGeneralSection,
    draftKeys: GENERAL_DRAFT_KEYS,
  },
  {
    id: 'storage',
    get label() {
      return i18n.t('sites:sections.storage.label');
    },
    get description() {
      return i18n.t('sites:sections.storage.description');
    },
    get group() {
      return i18n.t('sites:groups.site');
    },
    icon: HardDrives,
    component: SiteStorageSection,
    draftKeys: STORAGE_DRAFT_KEYS,
  },
  {
    id: 'email',
    get label() {
      return i18n.t('sites:sections.email.label');
    },
    get description() {
      return i18n.t('sites:sections.email.description');
    },
    get group() {
      return i18n.t('sites:groups.site');
    },
    icon: EnvelopeSimple,
    component: SiteEmailSection,
    draftKeys: EMAIL_DRAFT_KEYS,
  },
  {
    id: 'languages',
    get label() {
      return i18n.t('sites:sections.languages.label');
    },
    get description() {
      return i18n.t('sites:sections.languages.description');
    },
    get group() {
      return i18n.t('sites:groups.site');
    },
    icon: Translate,
    component: SiteLanguagesSection,
    draftKeys: [],
  },
  {
    id: 'api',
    get label() {
      return i18n.t('sites:sections.api.label');
    },
    get description() {
      return i18n.t('sites:sections.api.description');
    },
    get group() {
      return i18n.t('sites:groups.developers');
    },
    icon: Code,
    component: SiteAPISection,
    draftKeys: API_DRAFT_KEYS,
  },
  {
    id: 'preview',
    get label() {
      return i18n.t('sites:sections.preview.label');
    },
    get description() {
      return i18n.t('sites:sections.preview.description');
    },
    get group() {
      return i18n.t('sites:groups.developers');
    },
    icon: Eye,
    component: SitePreviewSection,
    draftKeys: PREVIEW_DRAFT_KEYS,
  },
  {
    id: 'api-keys',
    get label() {
      return i18n.t('sites:sections.apiKeys.label');
    },
    get description() {
      return i18n.t('sites:sections.apiKeys.description');
    },
    get group() {
      return i18n.t('sites:groups.developers');
    },
    icon: Key,
    component: SiteAPIKeysSection,
    draftKeys: [],
  },
  {
    id: 'caching',
    get label() {
      return i18n.t('sites:sections.caching.label');
    },
    get description() {
      return i18n.t('sites:sections.caching.description');
    },
    get group() {
      return i18n.t('sites:groups.developers');
    },
    icon: Lightning,
    component: SiteCachingSection,
    draftKeys: [],
  },
  {
    id: 'ai-apps',
    get label() {
      return i18n.t('sites:sections.aiApps.label');
    },
    get description() {
      return i18n.t('sites:sections.aiApps.description');
    },
    get group() {
      return i18n.t('sites:groups.developers');
    },
    icon: Robot,
    component: SiteAIAppsSection,
    draftKeys: AGENT_DRAFT_KEYS,
  },
  {
    id: 'danger',
    get label() {
      return i18n.t('sites:sections.danger.label');
    },
    get description() {
      return i18n.t('sites:sections.danger.description');
    },
    get group() {
      return i18n.t('sites:groups.advanced');
    },
    icon: WarningOctagon,
    component: SiteDangerSection,
    draftKeys: [],
  },
];
