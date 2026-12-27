import { Plugs } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { useSavePluginConfig } from '@/hooks/usePlugins';
import type { PluginDetail } from '@/lib/api';
import { PluginConfigField, PluginConfigSection } from './PluginConfigSection';
import { notifyPluginStateSaved } from './PluginStatus';
import { pluginConfigError } from './pluginConfigFields';

type OpenAIConfigDraft = {
  model: string;
  reasoning_effort: string;
  text_verbosity: string;
  max_output_tokens: number;
  timeout_seconds: number;
  api_key_configured: boolean;
  api_key: string;
};

const DEFAULT_MAX_OUTPUT_TOKENS = 1200;
const MAX_OUTPUT_TOKENS_LIMIT = 16000;
const DEFAULT_TIMEOUT_SECONDS = 45;
const TIMEOUT_SECONDS_LIMIT = 120;

/** The stored API key is never returned; the draft starts it blank. */
function toDraft(detail: PluginDetail | undefined): OpenAIConfigDraft {
  const config = detail?.global_config ?? {};
  return {
    model: String(config.model ?? 'gpt-5.5'),
    reasoning_effort: String(config.reasoning_effort ?? 'low'),
    text_verbosity: String(config.text_verbosity ?? 'low'),
    max_output_tokens: Number(
      config.max_output_tokens ?? DEFAULT_MAX_OUTPUT_TOKENS,
    ),
    timeout_seconds: Number(config.timeout_seconds ?? DEFAULT_TIMEOUT_SECONDS),
    api_key_configured: Boolean(config.api_key_configured),
    api_key: '',
  };
}

/** Falls back to `fallback` for empty/invalid input and caps at `max`. */
function boundedNumber(value: string, fallback: number, max: number) {
  return Math.min(Number(value) || fallback, max);
}

export function OpenAIPluginConfig({
  detail,
  loading,
}: {
  detail: PluginDetail | undefined;
  loading: boolean;
}) {
  const { t } = useTranslation('plugins');
  const [draft, setDraft] = useState(() => toDraft(detail));
  const saveConfig = useSavePluginConfig('ai.openai');

  const patch = (next: Partial<OpenAIConfigDraft>) =>
    setDraft((current) => ({ ...current, ...next }));

  const save = () =>
    saveConfig.mutate(
      {
        model: draft.model,
        reasoning_effort: draft.reasoning_effort,
        text_verbosity: draft.text_verbosity,
        max_output_tokens: draft.max_output_tokens,
        timeout_seconds: draft.timeout_seconds,
        api_key: draft.api_key,
      },
      {
        onSuccess: (nextDetail) => {
          setDraft(toDraft(nextDetail));
          notifyPluginStateSaved(nextDetail, t('config.saved'));
        },
        onError: (error: Error) =>
          toast.error(pluginConfigError('ai.openai', error)),
      },
    );

  return (
    <PluginConfigSection
      icon={<Plugs className="h-4 w-4 text-muted-foreground" />}
      title={t('openai.title')}
      loading={loading}
      saving={saveConfig.isPending}
      onSave={save}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <PluginConfigField
          id="openai-model"
          label={t('openai.model')}
          value={draft.model}
          onChange={(event) => patch({ model: event.target.value })}
          placeholder="gpt-5.5"
        />
        <PluginConfigField
          id="openai-api-key"
          required={!draft.api_key_configured}
          label={t('openai.apiKey')}
          type="password"
          value={draft.api_key}
          onChange={(event) => patch({ api_key: event.target.value })}
          placeholder={
            draft.api_key_configured ? t('openai.keepStoredKey') : 'sk-...'
          }
          hint={draft.api_key_configured && t('openai.keyConfigured')}
        />
      </div>

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <PluginConfigField
          id="openai-reasoning-effort"
          label={t('openai.reasoningEffort')}
          value={draft.reasoning_effort}
          onChange={(event) => patch({ reasoning_effort: event.target.value })}
        />
        <PluginConfigField
          id="openai-text-verbosity"
          label={t('openai.textVerbosity')}
          value={draft.text_verbosity}
          onChange={(event) => patch({ text_verbosity: event.target.value })}
        />
        <PluginConfigField
          id="openai-max-output-tokens"
          label={t('openai.maxOutputTokens')}
          type="number"
          value={draft.max_output_tokens}
          onChange={(event) =>
            patch({
              max_output_tokens: boundedNumber(
                event.target.value,
                DEFAULT_MAX_OUTPUT_TOKENS,
                MAX_OUTPUT_TOKENS_LIMIT,
              ),
            })
          }
        />
        <PluginConfigField
          id="openai-timeout-seconds"
          label={t('openai.timeoutSeconds')}
          type="number"
          value={draft.timeout_seconds}
          onChange={(event) =>
            patch({
              timeout_seconds: boundedNumber(
                event.target.value,
                DEFAULT_TIMEOUT_SECONDS,
                TIMEOUT_SECONDS_LIMIT,
              ),
            })
          }
        />
      </div>
    </PluginConfigSection>
  );
}
