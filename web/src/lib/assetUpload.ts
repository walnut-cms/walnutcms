import {
  browserCanRender,
  renderImage,
  THUMBNAIL_TRANSFORM,
} from './imageRendition';

/**
 * Builds the multipart body for an asset upload. For images the browser
 * renders the admin thumbnail and sends it with the original, so the server
 * only validates its header. If rendering is not possible the upload proceeds
 * without one and the server renders the thumbnail in the background.
 */
export async function buildAssetUploadForm(
  file: File,
  fields: Record<string, string | null | undefined> = {},
): Promise<FormData> {
  const formData = new FormData();
  formData.append('file', file);
  for (const [key, value] of Object.entries(fields)) {
    if (value) formData.append(key, value);
  }
  if (browserCanRender(file.type)) {
    try {
      const thumbnail = await renderImage(file, file.type, THUMBNAIL_TRANSFORM);
      formData.append('thumbnail', thumbnail, `thumbnail-${file.name}`);
    } catch {
      // The thumbnail is best effort; the server fallback covers it.
    }
  }
  return formData;
}
