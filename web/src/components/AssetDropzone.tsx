import {
  CheckCircle,
  CircleNotch,
  UploadSimple,
  WarningCircle,
  X,
} from '@phosphor-icons/react';
import { useEffect, useRef, useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { i18n } from '@/i18n';
import type { Asset } from '@/lib/api';
import { buildAssetUploadForm } from '@/lib/assetUpload';
import { createDeviceProof, DEVICE_PROOF_HEADER_NAME } from '@/lib/deviceProof';
import { cn } from '@/lib/utils';
import { Button } from './ui/button';
import { Progress } from './ui/progress';

export interface UploadItem {
  id: string;
  file: File;
  progress: number;
  status: 'pending' | 'uploading' | 'success' | 'error';
  error?: string;
}

interface UseAssetUploadOptions {
  siteId: string;
  onUploadComplete: (uploadedAssets: Asset[]) => void;
}

const MAX_CONCURRENT_UPLOADS = 3;

interface UploadResult {
  succeeded: boolean;
  asset: Asset | null;
}

interface QueuedUpload {
  run: () => Promise<UploadResult>;
  resolve: (result: UploadResult) => void;
}

/** Owns upload state so it survives dialogs opening/closing. Render
 * `UploadProgressPanel` with the returned `uploads` to show progress. */
export function useAssetUpload({
  siteId,
  onUploadComplete,
}: UseAssetUploadOptions) {
  const [uploads, setUploads] = useState<UploadItem[]>([]);
  const activeRequestsRef = useRef(new Set<XMLHttpRequest>());
  const activeUploadCountRef = useRef(0);
  const uploadQueueRef = useRef<QueuedUpload[]>([]);
  const mountedRef = useRef(true);

  const uploadOne = async (
    item: UploadItem,
    folderId: string | null,
  ): Promise<Asset | null> => {
    if (!mountedRef.current) {
      throw new Error(i18n.t('assets:upload.canceled'));
    }

    const formData = await buildAssetUploadForm(item.file, {
      folder_id: folderId,
    });
    if (!mountedRef.current) {
      throw new Error(i18n.t('assets:upload.canceled'));
    }

    const requestTarget = `/api/admin/${siteId}/assets`;

    let deviceProof: string | null;
    try {
      deviceProof = await createDeviceProof('POST', requestTarget);
    } catch {
      if (mountedRef.current) {
        setUploads((prev) =>
          prev.map((f) =>
            f.id === item.id
              ? {
                  ...f,
                  status: 'error',
                  error: i18n.t('assets:upload.unauthorized'),
                }
              : f,
          ),
        );
      }
      throw new Error(i18n.t('assets:upload.unauthorized'));
    }

    if (!mountedRef.current) {
      throw new Error(i18n.t('assets:upload.canceled'));
    }

    const xhr = new XMLHttpRequest();
    const handleProgress = (e: ProgressEvent) => {
      if (e.lengthComputable) {
        const progress = Math.round((e.loaded / e.total) * 100);
        setUploads((prev) =>
          prev.map((f) =>
            f.id === item.id ? { ...f, progress, status: 'uploading' } : f,
          ),
        );
      }
    };

    xhr.upload.addEventListener('progress', handleProgress);
    activeRequestsRef.current.add(xhr);

    return new Promise<Asset | null>((resolve, reject) => {
      const cleanup = () => {
        xhr.upload.removeEventListener?.('progress', handleProgress);
        xhr.onload = null;
        xhr.onerror = null;
        xhr.onabort = null;
        activeRequestsRef.current.delete(xhr);
      };

      const rejectUpload = (message: string) => {
        cleanup();
        if (mountedRef.current) {
          setUploads((prev) =>
            prev.map((f) =>
              f.id === item.id ? { ...f, status: 'error', error: message } : f,
            ),
          );
        }
        reject(new Error(message));
      };

      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          let uploadedAsset: Asset | null = null;
          if (xhr.responseText) {
            try {
              const payload = JSON.parse(xhr.responseText);
              uploadedAsset = (payload?.data ?? payload) as Asset;
            } catch {
              uploadedAsset = null;
            }
          }
          cleanup();
          if (mountedRef.current) {
            setUploads((prev) =>
              prev.map((f) =>
                f.id === item.id
                  ? { ...f, progress: 100, status: 'success' }
                  : f,
              ),
            );
          }
          resolve(uploadedAsset);
        } else {
          rejectUpload(i18n.t('assets:upload.failed'));
        }
      };

      xhr.onerror = () => {
        rejectUpload(i18n.t('errors:network'));
      };

      xhr.onabort = () => rejectUpload(i18n.t('assets:upload.canceled'));

      xhr.open('POST', requestTarget);
      xhr.withCredentials = true;
      if (deviceProof) {
        xhr.setRequestHeader(DEVICE_PROOF_HEADER_NAME, deviceProof);
      }
      xhr.send(formData);
    });
  };

  const drainUploadQueue = () => {
    while (
      mountedRef.current &&
      activeUploadCountRef.current < MAX_CONCURRENT_UPLOADS
    ) {
      const queuedUpload = uploadQueueRef.current.shift();
      if (!queuedUpload) return;

      activeUploadCountRef.current += 1;
      void queuedUpload
        .run()
        .then(queuedUpload.resolve, () => {
          queuedUpload.resolve({ succeeded: false, asset: null });
        })
        .finally(() => {
          activeUploadCountRef.current -= 1;
          drainUploadQueue();
        });
    }
  };

  useEffect(() => {
    mountedRef.current = true;

    return () => {
      mountedRef.current = false;
      for (const request of activeRequestsRef.current) {
        request.abort?.();
      }
      activeRequestsRef.current.clear();

      for (const queuedUpload of uploadQueueRef.current.splice(0)) {
        queuedUpload.resolve({ succeeded: false, asset: null });
      }
    };
  }, []);

  const uploadFiles = async (
    fileList: FileList | File[],
    folderId: string | null,
  ) => {
    const newItems: UploadItem[] = Array.from(fileList).map((file) => ({
      id: `${Date.now()}-${Math.random().toString(36).slice(2, 11)}`,
      file,
      progress: 0,
      status: 'pending' as const,
    }));
    if (newItems.length === 0) return;

    setUploads((prev) => [...prev, ...newItems]);

    const results = await Promise.all(
      newItems.map(
        (item) =>
          new Promise<UploadResult>((resolve) => {
            uploadQueueRef.current.push({
              run: async () => {
                try {
                  return {
                    succeeded: true,
                    asset: await uploadOne(item, folderId),
                  };
                } catch {
                  return { succeeded: false, asset: null };
                }
              },
              resolve,
            });
            drainUploadQueue();
          }),
      ),
    );

    const uploadedAssets: Asset[] = [];
    let successfulUploads = 0;
    for (const result of results) {
      if (!result.succeeded) continue;
      successfulUploads += 1;
      if (result.asset) uploadedAssets.push(result.asset);
    }

    if (mountedRef.current && successfulUploads > 0) {
      onUploadComplete(uploadedAssets);
    }
  };

  const clearCompleted = () => {
    setUploads((prev) => prev.filter((f) => f.status !== 'success'));
  };

  const clearAll = () => {
    setUploads([]);
  };

  return { uploads, uploadFiles, clearCompleted, clearAll };
}

interface UploadDropzoneProps {
  onFiles: (files: File[]) => void;
  accept?: string;
  className?: string;
}

export function UploadDropzone({
  onFiles,
  accept,
  className,
}: UploadDropzoneProps) {
  const { t } = useTranslation('assets');
  const [isDragging, setIsDragging] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  return (
    <button
      type="button"
      onDragOver={(e) => {
        e.preventDefault();
        e.stopPropagation();
        setIsDragging(true);
      }}
      onDragLeave={(e) => {
        e.preventDefault();
        e.stopPropagation();
        setIsDragging(false);
      }}
      onDrop={(e) => {
        e.preventDefault();
        e.stopPropagation();
        setIsDragging(false);
        if (e.dataTransfer.files.length > 0) {
          onFiles(Array.from(e.dataTransfer.files));
        }
      }}
      onClick={() => fileInputRef.current?.click()}
      className={cn(
        'flex w-full cursor-pointer flex-col items-center justify-center gap-3 rounded-lg border border-dashed px-6 py-10 text-center transition-colors',
        isDragging
          ? 'border-primary bg-primary/5'
          : 'border-border hover:border-muted-foreground/40 hover:bg-muted/40',
        className,
      )}
    >
      <input
        ref={fileInputRef}
        type="file"
        multiple
        accept={accept}
        className="hidden"
        onChange={(e) => {
          if (e.target.files && e.target.files.length > 0) {
            onFiles(Array.from(e.target.files));
          }
          e.target.value = '';
        }}
      />
      <span
        className={cn(
          'flex h-11 w-11 items-center justify-center rounded-full transition-colors',
          isDragging ? 'bg-primary/10' : 'bg-muted',
        )}
      >
        <UploadSimple
          className={cn(
            'h-5 w-5',
            isDragging ? 'text-primary' : 'text-muted-foreground',
          )}
        />
      </span>
      <span className="space-y-1">
        <span className="block text-sm font-medium">
          {isDragging ? (
            t('upload.drop')
          ) : (
            <Trans
              t={t}
              i18nKey="upload.dragOrBrowse"
              components={{
                browse: (
                  <span className="text-primary underline underline-offset-2" />
                ),
              }}
            />
          )}
        </span>
        <span className="block text-xs text-muted-foreground">
          {t('upload.multiple')}
        </span>
      </span>
    </button>
  );
}

interface UploadProgressPanelProps {
  uploads: UploadItem[];
  onClearCompleted: () => void;
  onClearAll: () => void;
}

export function UploadProgressPanel({
  uploads,
  onClearCompleted,
  onClearAll,
}: UploadProgressPanelProps) {
  const { t } = useTranslation('assets');
  if (uploads.length === 0) return null;

  const pendingCount = uploads.filter(
    (f) => f.status === 'pending' || f.status === 'uploading',
  ).length;
  const successCount = uploads.filter((f) => f.status === 'success').length;

  return (
    <div className="fixed bottom-4 right-4 w-96 bg-popover border border-border rounded-xl shadow-overlay z-50">
      <div className="flex items-center justify-between p-3 border-b">
        <div className="flex items-center gap-2">
          <span className="font-medium text-sm">
            {pendingCount > 0 ? t('upload.uploading') : t('upload.uploads')}
          </span>
          <span className="text-xs text-muted-foreground">
            ({successCount}/{uploads.length})
          </span>
        </div>
        <div className="flex items-center gap-1">
          {successCount > 0 && pendingCount === 0 && (
            <Button
              variant="ghost"
              size="sm"
              onClick={onClearCompleted}
              className="h-7 text-xs"
            >
              {t('upload.clear')}
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon"
            aria-label={t('upload.clearAll')}
            className="h-7 w-7"
            onClick={onClearAll}
          >
            <X className="h-4 w-4" />
          </Button>
        </div>
      </div>
      <div className="max-h-64 overflow-y-auto p-2 space-y-2">
        {uploads.map((file) => (
          <div
            key={file.id}
            className="flex items-center gap-3 p-2 rounded-sm bg-muted/30"
          >
            <div className="flex-1 min-w-0">
              <p className="text-xs font-medium truncate">{file.file.name}</p>
              <div className="flex items-center gap-2 mt-1">
                {file.status === 'uploading' && (
                  <>
                    <Progress value={file.progress} className="h-1.5 flex-1" />
                    <span className="text-xs text-muted-foreground w-8">
                      {file.progress}%
                    </span>
                  </>
                )}
                {file.status === 'pending' && (
                  <span className="text-xs text-muted-foreground">
                    {t('upload.waiting')}
                  </span>
                )}
                {file.status === 'success' && (
                  <span className="text-xs text-success flex items-center gap-1">
                    <CheckCircle className="h-3 w-3" /> {t('upload.uploaded')}
                  </span>
                )}
                {file.status === 'error' && (
                  <span className="text-xs text-destructive flex items-center gap-1">
                    <WarningCircle className="h-3 w-3" /> {file.error}
                  </span>
                )}
              </div>
            </div>
            {file.status === 'uploading' && (
              <CircleNotch className="h-4 w-4 animate-spin text-primary" />
            )}
            {file.status === 'success' && (
              <CheckCircle className="h-4 w-4 text-success" />
            )}
            {file.status === 'error' && (
              <WarningCircle className="h-4 w-4 text-destructive" />
            )}
          </div>
        ))}
      </div>
      {pendingCount > 0 && (
        <div className="p-2 border-t">
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <CircleNotch className="h-3 w-3 animate-spin" />
            <span>{t('upload.uploadingCount', { count: pendingCount })}</span>
          </div>
        </div>
      )}
    </div>
  );
}
