import { useTranslation } from 'react-i18next';
import { PLACEHOLDER_TYPES } from '@/components/forms/formDrafts';
import { useAIAvailability } from '@/hooks/useAIAvailability';
import {
  useSiteLocales,
  useTranslationMutations,
  useTranslations,
} from '@/hooks/useLocalization';
import { useSelectedSite } from '@/hooks/useSites';
import {
  type Asset,
  type Form,
  type FormTranslationContent,
  hasPermission,
  type TaxonomyTerm,
} from '@/lib/api';
import {
  type TextTranslation,
  type TranslatableText,
  TranslationsEditor,
} from './TranslationsEditor';

/**
 * Whether a site has more than one language. Translation sections only show
 * then: with one language, the default text is all there is.
 */
export function useHasSeveralLocales(siteId: string) {
  const { data: locales = [] } = useSiteLocales(siteId);
  return locales.length > 1;
}

/** Without a string, a value is left out so reads fall back to the default. */
function compact(values: Record<string, string>) {
  return Object.fromEntries(
    Object.entries(values).filter(([, value]) => value.trim() !== ''),
  );
}

export function TermTranslations({
  siteId,
  taxonomyKey,
  term,
}: {
  siteId: string;
  taxonomyKey: string;
  term: TaxonomyTerm;
}) {
  const { t } = useTranslation('taxonomies');
  const { site } = useSelectedSite();
  const { data: locales = [] } = useSiteLocales(siteId);
  const id = `${taxonomyKey}/${term.id}`;
  const { data = [], isLoading } = useTranslations('term', siteId, id);
  const { save, remove } = useTranslationMutations('term', siteId, id);
  const aiAvailable = useAIAvailability(siteId);

  const texts: TranslatableText[] = [
    { key: 'name', label: t('translations.name'), required: true },
    {
      key: 'slug',
      label: t('translations.slug'),
      mono: true,
      hint: t('translations.slugHint'),
    },
    {
      key: 'description',
      label: t('translations.description'),
      multiline: true,
    },
  ];
  const translations: TextTranslation[] = data.map((translation) => ({
    locale: translation.locale,
    values: {
      name: translation.name,
      slug: translation.slug,
      description: translation.description ?? '',
    },
  }));

  return (
    <TranslationsEditor
      siteId={siteId}
      locales={locales}
      texts={texts}
      base={{
        name: term.name,
        slug: term.slug,
        description: term.description ?? '',
      }}
      translations={translations}
      loading={isLoading}
      readOnly={!hasPermission(site, 'taxonomies:manage')}
      aiAvailable={aiAvailable}
      onSave={(locale, values) =>
        save.mutateAsync({
          locale,
          input: {
            name: values.name?.trim() ?? '',
            slug: values.slug?.trim() || undefined,
            description: values.description?.trim() || undefined,
          },
        })
      }
      onRemove={(locale) => remove.mutateAsync(locale)}
    />
  );
}

export function AssetTranslations({
  siteId,
  asset,
}: {
  siteId: string;
  asset: Asset;
}) {
  const { t } = useTranslation('assets');
  const { site } = useSelectedSite();
  const { data: locales = [] } = useSiteLocales(siteId);
  const { data = [], isLoading } = useTranslations('asset', siteId, asset.id);
  const { save, remove } = useTranslationMutations('asset', siteId, asset.id);
  const aiAvailable = useAIAvailability(siteId);

  return (
    <TranslationsEditor
      siteId={siteId}
      locales={locales}
      texts={[
        { key: 'alt_text', label: t('translations.altText') },
        { key: 'caption', label: t('translations.caption') },
      ]}
      base={{ alt_text: asset.alt_text ?? '', caption: asset.caption ?? '' }}
      translations={data.map((translation) => ({
        locale: translation.locale,
        values: {
          alt_text: translation.alt_text ?? '',
          caption: translation.caption ?? '',
        },
      }))}
      loading={isLoading}
      readOnly={!hasPermission(site, 'assets:upload')}
      aiAvailable={aiAvailable}
      onSave={(locale, values) =>
        save.mutateAsync({ locale, input: compact(values) })
      }
      onRemove={(locale) => remove.mutateAsync(locale)}
    />
  );
}

// A form translation's texts are flattened to one key each, such as
// `email.label` or `topic.options.sales`, and folded back on save.
const OPTION_PART = '.options.';

function formTexts(
  form: Form,
  t: ReturnType<typeof useTranslation<'forms'>>['t'],
) {
  const texts: TranslatableText[] = [];
  const base: Record<string, string> = {};
  for (const field of form.schema?.fields ?? []) {
    const group = field.label || field.key;
    texts.push({
      key: `${field.key}.label`,
      label: t('translations.label'),
      group,
    });
    base[`${field.key}.label`] = field.label;
    if (PLACEHOLDER_TYPES.includes(field.type)) {
      texts.push({
        key: `${field.key}.placeholder`,
        label: t('translations.placeholder'),
        group,
      });
      base[`${field.key}.placeholder`] = field.placeholder ?? '';
    }
    for (const option of field.options ?? []) {
      const key = `${field.key}${OPTION_PART}${option.value}`;
      texts.push({
        key,
        label: t('translations.option', { value: option.value }),
        group,
      });
      base[key] = option.label;
    }
  }
  return { texts, base };
}

function flattenFormTranslation(content: FormTranslationContent) {
  const values: Record<string, string> = {};
  for (const [fieldKey, field] of Object.entries(content.fields ?? {})) {
    if (field.label) values[`${fieldKey}.label`] = field.label;
    if (field.placeholder)
      values[`${fieldKey}.placeholder`] = field.placeholder;
    for (const [value, label] of Object.entries(field.options ?? {})) {
      values[`${fieldKey}${OPTION_PART}${value}`] = label;
    }
  }
  return values;
}

function foldFormTranslation(
  form: Form,
  values: Record<string, string>,
): FormTranslationContent {
  const fields: FormTranslationContent['fields'] = {};
  for (const field of form.schema?.fields ?? []) {
    const label = values[`${field.key}.label`]?.trim();
    const placeholder = values[`${field.key}.placeholder`]?.trim();
    const options: Record<string, string> = {};
    for (const option of field.options ?? []) {
      const text = values[`${field.key}${OPTION_PART}${option.value}`]?.trim();
      if (text) options[option.value] = text;
    }
    if (!label && !placeholder && Object.keys(options).length === 0) continue;
    fields[field.key] = {
      ...(label && { label }),
      ...(placeholder && { placeholder }),
      ...(Object.keys(options).length > 0 && { options }),
    };
  }
  return { fields };
}

export function FormTranslations({
  siteId,
  form,
}: {
  siteId: string;
  form: Form;
}) {
  const { t } = useTranslation('forms');
  const { site } = useSelectedSite();
  const { data: locales = [] } = useSiteLocales(siteId);
  const { data = [], isLoading } = useTranslations('form', siteId, form.id);
  const { save, remove } = useTranslationMutations('form', siteId, form.id);
  const aiAvailable = useAIAvailability(siteId);
  const { texts, base } = formTexts(form, t);

  if (texts.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        {t('translations.noFields')}
      </p>
    );
  }

  return (
    <TranslationsEditor
      siteId={siteId}
      locales={locales}
      texts={texts}
      base={base}
      translations={data.map((translation) => ({
        locale: translation.locale,
        values: flattenFormTranslation(translation.content),
      }))}
      loading={isLoading}
      readOnly={!hasPermission(site, 'forms:manage')}
      aiAvailable={aiAvailable}
      onSave={(locale, values) =>
        save.mutateAsync({
          locale,
          input: foldFormTranslation(form, values),
        })
      }
      onRemove={(locale) => remove.mutateAsync(locale)}
    />
  );
}
