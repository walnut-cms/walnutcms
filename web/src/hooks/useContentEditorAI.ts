import { useCallback, useState } from 'react';
import type { AIGenerateResponse, AIOperation } from '@/lib/api';
import {
  draftBlocksToTipTapDoc,
  markdownToTipTapDoc,
  plainTextToTipTapDoc,
} from '@/lib/tiptapConversion';

type UseContentEditorAIOptions = {
  /** Key of the rich-text content field that receives outlines and drafts. */
  contentFieldKey?: string;
  onFieldChange: (fieldKey: string, value: unknown) => void;
  onSlugChange: (slug: string) => void;
  onMergeTaxonomyTermIds: (termIds: Record<string, string[]>) => void;
};

/**
 * State machine for the content editor's AI workflows: the metadata dialog,
 * the per-field inline panel, and applying generated values back into the
 * local draft. All mutations flow through the callbacks so the page keeps
 * owning the draft state and dirty tracking.
 */
export function useContentEditorAI({
  contentFieldKey,
  onFieldChange,
  onSlugChange,
  onMergeTaxonomyTermIds,
}: UseContentEditorAIOptions) {
  const [aiMetadataOpen, setAIMetadataOpen] = useState(false);
  const [aiInlineFieldKey, setAIInlineFieldKey] = useState<string | null>(null);
  const [aiInlineDefaultOp, setAIInlineDefaultOp] =
    useState<AIOperation>('rewrite');

  // Stable so memoized field editors that receive them do not re-render on
  // every draft change.
  const openAIInline = useCallback(
    (fieldKey: string, operation?: AIOperation) => {
      setAIInlineFieldKey(fieldKey);
      setAIInlineDefaultOp(operation || 'rewrite');
    },
    [],
  );

  const closeAIInline = useCallback(() => setAIInlineFieldKey(null), []);

  const handleAIInlineApply = (
    fieldKey: string,
    fieldType: string,
    text: string,
  ) => {
    onFieldChange(
      fieldKey,
      fieldType === 'rich_text' ? markdownToTipTapDoc(text) : text,
    );
    setAIInlineFieldKey(null);
  };

  const handleAIMetadataApplyFields = (
    values: Record<string, unknown>,
    slugValue?: string,
  ) => {
    for (const [key, value] of Object.entries(values)) {
      onFieldChange(key, value);
    }
    if (slugValue) {
      onSlugChange(slugValue);
    }
  };

  const handleAIMetadataApplyTaxonomies = (
    newTaxonomyTermIds: Record<string, string[]>,
  ) => {
    onMergeTaxonomyTermIds(newTaxonomyTermIds);
  };

  const handleAIApplyOutline = (outline: AIGenerateResponse['outline']) => {
    if (!contentFieldKey || outline.length === 0) return;
    onFieldChange(
      contentFieldKey,
      plainTextToTipTapDoc(
        outline
          .map((section) =>
            [section.heading, ...section.bullets.map((item) => `- ${item}`)]
              .filter(Boolean)
              .join('\n'),
          )
          .join('\n\n'),
      ),
    );
  };

  const handleAIApplyDraft = (
    draft: NonNullable<AIGenerateResponse['draft']>,
  ) => {
    if (!contentFieldKey || !draft.blocks?.length) return;
    onFieldChange(contentFieldKey, draftBlocksToTipTapDoc(draft.blocks));
  };

  return {
    aiMetadataOpen,
    setAIMetadataOpen,
    aiInlineFieldKey,
    aiInlineDefaultOp,
    openAIInline,
    closeAIInline,
    handleAIInlineApply,
    handleAIMetadataApplyFields,
    handleAIMetadataApplyTaxonomies,
    handleAIApplyOutline,
    handleAIApplyDraft,
  };
}
