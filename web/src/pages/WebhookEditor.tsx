import { ArrowClockwise, Warning } from '@phosphor-icons/react';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate, useParams } from 'react-router';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Notice } from '@/components/ui/notice';
import {
  BackLink,
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { SecretDialog } from '@/components/ui/secret-dialog';
import {
  Section,
  SectionContent,
  SectionDescription,
  SectionHeader,
  SectionTitle,
} from '@/components/ui/section';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { HeaderBuilder } from '@/components/webhooks/HeaderBuilder';
import { LabeledField } from '@/components/webhooks/LabeledField';
import { PayloadMappingBuilder } from '@/components/webhooks/PayloadMappingBuilder';
import { WebhookDeliveries } from '@/components/webhooks/WebhookDeliveries';
import { useAuth } from '@/contexts/AuthContext';
import { useSiteStore } from '@/hooks/useSites';
import {
  useWebhook,
  useWebhookMetadata,
  useWebhookMutations,
} from '@/hooks/useWebhooks';
import { i18n } from '@/i18n';
import {
  hasPermission,
  type WebhookEndpointInput,
  type WebhookEventDefinition,
  type WebhookFilters,
  type WebhookPayloadMapping,
  type WebhookPayloadMode,
} from '@/lib/api';
import { withDraftKey } from '@/lib/draftKey';
import { formatList } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

const emptyFilters: WebhookFilters = {
  content_type_keys: [],
  from_stage_keys: [],
  to_stage_keys: [],
  actor_types: [],
  actor_ids: [],
  sources: [],
  asset_mime_types: [],
};

const emptyInput: WebhookEndpointInput = {
  name: '',
  description: '',
  url: '',
  status: 'active',
  event_types: [],
  filters: emptyFilters,
  payload_mode: 'full',
  payload_mappings: [],
  headers: [],
  log_retention_days: 30,
};

function commaList(value: string) {
  return [
    ...new Set(
      value
        .split(',')
        .map((item) => item.trim())
        .filter(Boolean),
    ),
  ];
}

function customPreviewData(mappings: WebhookPayloadMapping[]) {
  const result: Record<string, unknown> = {};
  mappings.forEach((mapping) => {
    if (!mapping.target_path) return;
    const segments = mapping.target_path.split('.');
    let current = result;
    segments.forEach((segment, index) => {
      if (index === segments.length - 1) {
        current[segment] =
          mapping.kind === 'literal'
            ? mapping.literal
            : `<${mapping.source_path}>`;
      } else {
        const next = current[segment];
        if (!next || typeof next !== 'object' || Array.isArray(next))
          current[segment] = {};
        current = current[segment] as Record<string, unknown>;
      }
    });
  });
  return result;
}

function validate(input: WebhookEndpointInput) {
  const t = i18n.t;
  if (!input.name.trim()) return t('webhooks:editor.validation.nameRequired');
  if (input.name.length > 120)
    return t('webhooks:editor.validation.nameLength', { count: 120 });
  if (input.description.length > 500)
    return t('webhooks:editor.validation.descriptionLength', { count: 500 });
  try {
    const url = new URL(input.url);
    if (url.protocol !== 'https:') return t('webhooks:editor.validation.https');
    if (url.username || url.password || url.hash)
      return t('webhooks:editor.validation.urlParts');
  } catch {
    return t('webhooks:editor.validation.url');
  }
  if (input.event_types.length === 0)
    return t('webhooks:editor.validation.events');
  if (input.headers.length > 20)
    return t('webhooks:editor.validation.headerCount', { count: 20 });
  if (Object.values(input.filters).some((values) => values.length > 50))
    return t('webhooks:editor.validation.filterValues', { count: 50 });
  if (input.payload_mappings.length > 50)
    return t('webhooks:editor.validation.mappingCount', { count: 50 });
  if (
    input.payload_mode === 'custom' &&
    input.payload_mappings.some(
      (mapping) =>
        !mapping.target_path.trim() ||
        (mapping.kind === 'source' && !mapping.source_path),
    )
  )
    return t('webhooks:editor.validation.mappingIncomplete');
  const targets = input.payload_mappings.map((mapping) =>
    mapping.target_path.trim(),
  );
  for (const target of targets) {
    const segments = target.split('.');
    if (
      segments.length > 8 ||
      segments.some((segment) => !/^[A-Za-z0-9_-]{1,64}$/.test(segment))
    )
      return t('webhooks:editor.validation.mappingInvalid', { target });
    if (
      targets.some(
        (other) =>
          other !== target &&
          (other.startsWith(`${target}.`) || target.startsWith(`${other}.`)),
      ) ||
      targets.filter((other) => other === target).length > 1
    )
      return t('webhooks:editor.validation.mappingConflict', { target });
  }
  const headerNames = input.headers.map((header) =>
    header.name.trim().toLowerCase(),
  );
  for (let index = 0; index < input.headers.length; index += 1) {
    const header = input.headers[index];
    const name = headerNames[index];
    if (
      !name ||
      name.length > 128 ||
      !/^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/.test(name)
    )
      return t('webhooks:editor.validation.headerInvalid', {
        name: header.name,
      });
    if (headerNames.filter((item) => item === name).length > 1)
      return t('webhooks:editor.validation.headerDuplicate', { name });
    if (
      name.startsWith('walnut-') ||
      [
        'host',
        'content-length',
        'connection',
        'transfer-encoding',
        'cookie',
        'set-cookie',
      ].includes(name)
    )
      return t('webhooks:editor.validation.headerReserved', { name });
    if (name === 'authorization' && !header.is_secret)
      return t('webhooks:editor.validation.authorizationSecret');
    if ((header.value?.length ?? 0) > 4096)
      return t('webhooks:editor.validation.headerSize', { name });
  }
  return '';
}

export function WebhookEditor() {
  const { t } = useTranslation('webhooks');
  const { webhookId } = useParams();
  const isNew = !webhookId;
  const siteId = useSiteStore();
  const navigate = useNavigate();
  const { user } = useAuth();
  const canManage = hasPermission(user, 'webhooks:manage');
  const canRotate = hasPermission(user, 'webhooks:rotate_secret');
  const metadata = useWebhookMetadata(siteId);
  const endpoint = useWebhook(siteId, webhookId);
  const mutations = useWebhookMutations();
  const [input, setInput] = useState<WebhookEndpointInput>(emptyInput);
  const [secret, setSecret] = useState('');
  const [secretCopied, setSecretCopied] = useState(false);
  const [pendingCreatedId, setPendingCreatedId] = useState('');
  const [selectedPreviewEvent, setSelectedPreviewEvent] = useState('');
  const [testOpen, setTestOpen] = useState(false);

  useEffect(() => {
    if (!endpoint.data) return;
    setInput({
      name: endpoint.data.name,
      description: endpoint.data.description,
      url: endpoint.data.url,
      status: endpoint.data.status,
      event_types: endpoint.data.event_types,
      filters: endpoint.data.filters,
      payload_mode: endpoint.data.payload_mode,
      payload_mappings: endpoint.data.payload_mappings.map((mapping) =>
        withDraftKey({ ...mapping }),
      ),
      headers: endpoint.data.headers.map((header) =>
        withDraftKey({ ...header }),
      ),
      log_retention_days: endpoint.data.log_retention_days,
    });
  }, [endpoint.data]);

  const previewEvent = input.event_types.includes(selectedPreviewEvent)
    ? selectedPreviewEvent
    : input.event_types[0] || '';
  const selectedEventTypes = useMemo(
    () => new Set(input.event_types),
    [input.event_types],
  );

  const eventGroups = useMemo(() => {
    const groups = new Map<string, WebhookEventDefinition[]>();
    metadata.data?.events.forEach((event) => {
      const events = groups.get(event.group) ?? [];
      events.push(event);
      groups.set(event.group, events);
    });
    return groups;
  }, [metadata.data]);

  const relevantFilters = useMemo(() => {
    const keys = new Set<string>();
    for (const event of metadata.data?.events || []) {
      if (!selectedEventTypes.has(event.type)) continue;
      for (const key of event.filter_keys) {
        keys.add(key);
      }
    }
    return keys;
  }, [metadata.data, selectedEventTypes]);

  const mappingWarnings = useMemo(() => {
    if (input.payload_mode !== 'custom') return [];
    return input.payload_mappings.flatMap((mapping) => {
      if (mapping.kind !== 'source' || !mapping.source_path) return [];
      const missing = metadata.data?.events.filter(
        (event) =>
          selectedEventTypes.has(event.type) &&
          !event.source_paths.some(
            (path) =>
              mapping.source_path === path ||
              mapping.source_path?.startsWith(`${path}/`),
          ),
      );
      return missing?.length
        ? [
            t('editor.payload.unavailable', {
              path: mapping.source_path,
              events: formatList(missing.map((item) => item.type)),
            }),
          ]
        : [];
    });
  }, [
    input.payload_mappings,
    input.payload_mode,
    metadata.data,
    selectedEventTypes,
    t,
  ]);

  const save = async () => {
    const error = validate(input);
    if (error) {
      toast.error(error);
      return;
    }
    try {
      if (isNew) {
        const result = await mutations.create.mutateAsync({ siteId, input });
        setSecret(result.signing_secret);
        setPendingCreatedId(result.endpoint.id);
      } else {
        await mutations.update.mutateAsync({
          siteId,
          webhookId: webhookId as string,
          input,
        });
        toast.success(t('editor.saved'));
      }
    } catch (error) {
      toast.error(errorMessage(error, t('editor.saveFailed')));
    }
  };

  const rotate = async () => {
    if (!webhookId) return;
    try {
      const result = await mutations.rotate.mutateAsync({ siteId, webhookId });
      setSecret(result.signing_secret);
      setSecretCopied(false);
    } catch (error) {
      toast.error(errorMessage(error, t('editor.rotateFailed')));
    }
  };

  if (!siteId) {
    return (
      <div className="text-muted-foreground">{t('editor.selectSite')}</div>
    );
  }

  return (
    <Page>
      <BackLink to="/webhooks">{t('list.title')}</BackLink>
      <PageHeader>
        <PageHeading>
          <PageTitle>
            {isNew
              ? t('list.add')
              : endpoint.data?.name || t('editor.fallbackName')}
          </PageTitle>
          <PageDescription>{t('editor.description')}</PageDescription>
        </PageHeading>
        {canManage && (
          <PageActions>
            <Button
              onClick={() => void save()}
              disabled={
                mutations.create.isPending || mutations.update.isPending
              }
            >
              {t('editor.save')}
            </Button>
          </PageActions>
        )}
      </PageHeader>

      {endpoint.isError && !isNew ? (
        <div className="rounded-xl border p-8 text-center text-destructive">
          {t('editor.loadFailed')}
        </div>
      ) : endpoint.isLoading && !isNew ? (
        <div className="py-24 text-center">
          <ArrowClockwise className="mx-auto size-5 animate-spin" />
        </div>
      ) : (
        <Tabs defaultValue="configuration">
          {!isNew && (
            <TabsList>
              <TabsTrigger value="configuration">
                {t('editor.tabs.configuration')}
              </TabsTrigger>
              <TabsTrigger value="deliveries">
                {t('editor.tabs.deliveries')}
              </TabsTrigger>
            </TabsList>
          )}
          <TabsContent value="configuration">
            <Card className="mt-5">
              <CardContent className="px-6 py-2">
                <Section>
                  <SectionHeader>
                    <SectionTitle>{t('editor.destination.title')}</SectionTitle>
                    <SectionDescription>
                      {t('editor.destination.description')}
                    </SectionDescription>
                  </SectionHeader>
                  <SectionContent>
                    <LabeledField label={t('editor.destination.name')}>
                      <Input
                        aria-label={t('editor.destination.name')}
                        maxLength={120}
                        value={input.name}
                        disabled={!canManage}
                        onChange={(event) =>
                          setInput({ ...input, name: event.target.value })
                        }
                      />
                    </LabeledField>
                    <LabeledField
                      label={t('editor.destination.descriptionLabel')}
                    >
                      <Textarea
                        aria-label={t('editor.destination.descriptionLabel')}
                        maxLength={500}
                        value={input.description}
                        disabled={!canManage}
                        onChange={(event) =>
                          setInput({
                            ...input,
                            description: event.target.value,
                          })
                        }
                      />
                    </LabeledField>
                    <LabeledField label={t('editor.destination.url')}>
                      <Input
                        aria-label={t('editor.destination.url')}
                        type="url"
                        maxLength={2048}
                        placeholder="https://hooks.example.com/events"
                        value={input.url}
                        disabled={!canManage}
                        onChange={(event) =>
                          setInput({ ...input, url: event.target.value })
                        }
                      />
                    </LabeledField>
                    <LabeledField label={t('editor.destination.status')}>
                      <Select
                        value={input.status}
                        disabled={!canManage}
                        onValueChange={(status: 'active' | 'paused') =>
                          setInput({ ...input, status })
                        }
                      >
                        <SelectTrigger
                          aria-label={t('editor.destination.status')}
                        >
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="active">
                            {t('list.status.active')}
                          </SelectItem>
                          <SelectItem value="paused">
                            {t('list.status.paused')}
                          </SelectItem>
                        </SelectContent>
                      </Select>
                    </LabeledField>
                  </SectionContent>
                </Section>

                <Section>
                  <SectionHeader>
                    <SectionTitle>{t('editor.triggers.title')}</SectionTitle>
                    <SectionDescription>
                      {t('editor.triggers.description')}
                    </SectionDescription>
                  </SectionHeader>
                  <SectionContent>
                    {[...eventGroups.entries()].map(([group, events]) => (
                      <div key={group}>
                        <div className="mb-2 text-sm font-medium">{group}</div>
                        <div className="grid gap-2 sm:grid-cols-2">
                          {events.map((event) => (
                            <label
                              key={event.type}
                              className="flex items-start gap-3 rounded-lg border p-3 text-sm"
                            >
                              <Checkbox
                                checked={selectedEventTypes.has(event.type)}
                                disabled={!canManage}
                                onCheckedChange={(checked) =>
                                  setInput({
                                    ...input,
                                    event_types: checked
                                      ? [...input.event_types, event.type]
                                      : input.event_types.filter(
                                          (item) => item !== event.type,
                                        ),
                                  })
                                }
                              />
                              <span>
                                <span className="block font-medium">
                                  {event.label}
                                </span>
                                <span className="text-xs text-muted-foreground">
                                  {event.type}
                                </span>
                              </span>
                            </label>
                          ))}
                        </div>
                      </div>
                    ))}
                    {input.event_types.includes('content.entry.updated') && (
                      <Notice tone="warning">
                        <Warning />
                        <p>{t('editor.triggers.highVolume')}</p>
                      </Notice>
                    )}
                    <div className="grid gap-4 sm:grid-cols-2">
                      {(
                        [
                          'content_type_keys',
                          'from_stage_keys',
                          'to_stage_keys',
                          'actor_types',
                          'actor_ids',
                          'sources',
                          'asset_mime_types',
                        ] as const
                      )
                        .filter((key) => relevantFilters.has(key))
                        .map((key) => (
                          <LabeledField
                            key={key}
                            label={t('editor.triggers.filterLabel', {
                              label: t(`editor.triggers.filters.${key}`),
                            })}
                          >
                            <Input
                              aria-label={t(`editor.triggers.filters.${key}`)}
                              value={input.filters[key].join(', ')}
                              disabled={!canManage}
                              onChange={(event) =>
                                setInput({
                                  ...input,
                                  filters: {
                                    ...input.filters,
                                    [key]: commaList(event.target.value),
                                  },
                                })
                              }
                            />
                          </LabeledField>
                        ))}
                    </div>
                  </SectionContent>
                </Section>

                <Section>
                  <SectionHeader>
                    <SectionTitle>{t('editor.payload.title')}</SectionTitle>
                    <SectionDescription>
                      {t('editor.payload.description')}
                    </SectionDescription>
                  </SectionHeader>
                  <SectionContent>
                    <div className="flex flex-wrap gap-2">
                      {(
                        ['full', 'minimal', 'custom'] as WebhookPayloadMode[]
                      ).map((mode) => (
                        <Button
                          key={mode}
                          type="button"
                          variant={
                            input.payload_mode === mode ? 'default' : 'outline'
                          }
                          disabled={!canManage}
                          onClick={() =>
                            setInput({ ...input, payload_mode: mode })
                          }
                        >
                          {t(`editor.payload.modes.${mode}`)}
                        </Button>
                      ))}
                    </div>
                    {input.payload_mode === 'custom' && (
                      <PayloadMappingBuilder
                        mappings={input.payload_mappings}
                        sourcePaths={
                          metadata.data?.events.find(
                            (event) => event.type === previewEvent,
                          )?.source_paths ?? []
                        }
                        disabled={!canManage}
                        onChange={(payload_mappings) =>
                          setInput({ ...input, payload_mappings })
                        }
                      />
                    )}
                    {mappingWarnings.map((warning) => (
                      <Notice key={warning} tone="warning">
                        <Warning />
                        <p>{warning}</p>
                      </Notice>
                    ))}
                    {input.event_types.length > 0 && (
                      <div className="rounded-lg border bg-muted/30 p-4">
                        <div className="mb-3 flex items-center justify-between gap-3">
                          <div className="text-sm font-medium">
                            {t('editor.payload.preview')}
                          </div>
                          <Select
                            value={previewEvent}
                            onValueChange={setSelectedPreviewEvent}
                          >
                            <SelectTrigger className="w-64">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {input.event_types.map((event) => (
                                <SelectItem key={event} value={event}>
                                  {event}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        <pre className="max-h-64 overflow-auto whitespace-pre-wrap text-xs">
                          {JSON.stringify(
                            {
                              id: 'evt_…',
                              type: previewEvent,
                              api_version:
                                metadata.data?.api_version || '2026-07-01',
                              occurred_at: new Date().toISOString(),
                              site_id: siteId,
                              source: 'admin_api',
                              actor: { type: 'user', id: '…' },
                              correlation_id: '…',
                              test: false,
                              data:
                                input.payload_mode === 'minimal'
                                  ? { id: '…', version: 1 }
                                  : input.payload_mode === 'custom'
                                    ? customPreviewData(input.payload_mappings)
                                    : { id: '…', document: { title: '…' } },
                            },
                            null,
                            2,
                          )}
                        </pre>
                      </div>
                    )}
                  </SectionContent>
                </Section>

                <Section>
                  <SectionHeader>
                    <SectionTitle>{t('editor.security.title')}</SectionTitle>
                    <SectionDescription>
                      {t('editor.security.description')}
                    </SectionDescription>
                  </SectionHeader>
                  <SectionContent>
                    <HeaderBuilder
                      headers={input.headers}
                      disabled={!canManage}
                      onChange={(headers) => setInput({ ...input, headers })}
                    />
                    {!isNew && canRotate && (
                      <div>
                        <Button
                          variant="outline"
                          onClick={() => void rotate()}
                          disabled={mutations.rotate.isPending}
                        >
                          {t('editor.security.rotate')}
                        </Button>
                        <p className="mt-2 text-xs text-muted-foreground">
                          {t('editor.security.rotateHint')}
                        </p>
                      </div>
                    )}
                  </SectionContent>
                </Section>

                <Section>
                  <SectionHeader>
                    <SectionTitle>{t('editor.advanced.title')}</SectionTitle>
                  </SectionHeader>
                  <SectionContent>
                    <div className="grid gap-4 sm:grid-cols-2">
                      <LabeledField label={t('editor.advanced.apiVersion')}>
                        <Input
                          value={metadata.data?.api_version || '2026-07-01'}
                          disabled
                        />
                      </LabeledField>
                      <LabeledField label={t('editor.advanced.retention')}>
                        <Select
                          value={String(input.log_retention_days)}
                          disabled={!canManage}
                          onValueChange={(value) =>
                            setInput({
                              ...input,
                              log_retention_days: Number(value) as 7 | 30 | 90,
                            })
                          }
                        >
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {[7, 30, 90].map((days) => (
                              <SelectItem key={days} value={String(days)}>
                                {t('editor.advanced.days', { count: days })}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </LabeledField>
                    </div>
                  </SectionContent>
                </Section>
              </CardContent>
            </Card>
          </TabsContent>
          {!isNew && webhookId && (
            <TabsContent value="deliveries">
              <WebhookDeliveries
                siteId={siteId}
                webhookId={webhookId}
                eventTypes={input.event_types}
                testOpen={testOpen}
                setTestOpen={setTestOpen}
              />
            </TabsContent>
          )}
        </Tabs>
      )}

      <SecretDialog
        secret={secret}
        title={t('editor.secret.title')}
        description={t('editor.secret.description')}
        copied={secretCopied}
        onCopied={() => setSecretCopied(true)}
        onAcknowledge={() => {
          setSecret('');
          if (pendingCreatedId) navigate(`/webhooks/${pendingCreatedId}`);
          setPendingCreatedId('');
        }}
      />
    </Page>
  );
}
