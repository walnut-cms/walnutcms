import type { ComponentProps } from 'react';
import { onDemand } from '@/lib/onDemand';

// Dialogs the editor opens now and then, kept out of the code every entry
// downloads.

export const AIMetadataDialog = onDemand<
  ComponentProps<typeof import('./AIMetadataDialog').AIMetadataDialog>
>(() => import('./AIMetadataDialog').then((module) => module.AIMetadataDialog));

export const MediaPickerDialog = onDemand<
  ComponentProps<
    typeof import('@/components/MediaPickerDialog').MediaPickerDialog
  >
>(() =>
  import('@/components/MediaPickerDialog').then(
    (module) => module.MediaPickerDialog,
  ),
);

export const TranslateReviewDialog = onDemand<
  ComponentProps<typeof import('./TranslateReviewDialog').TranslateReviewDialog>
>(() =>
  import('./TranslateReviewDialog').then(
    (module) => module.TranslateReviewDialog,
  ),
);
