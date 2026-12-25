import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Asset } from '@/lib/api';
import { createDeviceProof } from '@/lib/deviceProof';
import { useAssetUpload } from './AssetDropzone';

vi.mock('@/lib/deviceProof', () => ({
  createDeviceProof: vi.fn(),
  DEVICE_PROOF_HEADER_NAME: 'X-CMS-Device-Proof',
}));

class MockXMLHttpRequest {
  static latest: MockXMLHttpRequest | null = null;
  static instances: MockXMLHttpRequest[] = [];
  static autoComplete = true;
  static activeRequests = 0;
  static maxActiveRequests = 0;

  upload = { addEventListener: vi.fn() };
  open = vi.fn();
  setRequestHeader = vi.fn();
  send = vi.fn(() => {
    MockXMLHttpRequest.activeRequests += 1;
    MockXMLHttpRequest.maxActiveRequests = Math.max(
      MockXMLHttpRequest.maxActiveRequests,
      MockXMLHttpRequest.activeRequests,
    );
    if (MockXMLHttpRequest.autoComplete) {
      queueMicrotask(() => this.complete());
    }
  });
  withCredentials = false;
  status = 201;
  responseText = JSON.stringify({
    data: {
      id: 'asset-1',
      filename: 'hero.png',
    },
  });
  onload: ((event: ProgressEvent) => void) | null = null;
  onerror: ((event: ProgressEvent) => void) | null = null;
  onabort: ((event: ProgressEvent) => void) | null = null;

  constructor() {
    MockXMLHttpRequest.latest = this;
    MockXMLHttpRequest.instances.push(this);
  }

  complete() {
    MockXMLHttpRequest.activeRequests -= 1;
    this.onload?.(new ProgressEvent('load'));
  }
}

function UploadHarness({
  onComplete,
  fileCount = 1,
}: {
  onComplete: (assets: Asset[]) => void;
  fileCount?: number;
}) {
  const { uploadFiles } = useAssetUpload({
    siteId: 'testsite',
    onUploadComplete: onComplete,
  });

  return (
    <button
      type="button"
      onClick={() =>
        void uploadFiles(
          Array.from(
            { length: fileCount },
            (_, index) =>
              new File(['png'], `hero-${index}.png`, { type: 'image/png' }),
          ),
          null,
        )
      }
    >
      Upload
    </button>
  );
}

describe('useAssetUpload', () => {
  beforeEach(() => {
    MockXMLHttpRequest.latest = null;
    MockXMLHttpRequest.instances = [];
    MockXMLHttpRequest.autoComplete = true;
    MockXMLHttpRequest.activeRequests = 0;
    MockXMLHttpRequest.maxActiveRequests = 0;
    vi.mocked(createDeviceProof).mockResolvedValue('signed-device-proof');
    vi.stubGlobal(
      'XMLHttpRequest',
      MockXMLHttpRequest as unknown as typeof XMLHttpRequest,
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('authenticates progress uploads with a device proof', async () => {
    const user = userEvent.setup();
    const onComplete = vi.fn();
    render(<UploadHarness onComplete={onComplete} />);

    await user.click(screen.getByRole('button', { name: 'Upload' }));

    await waitFor(() => expect(onComplete).toHaveBeenCalledTimes(1));
    expect(createDeviceProof).toHaveBeenCalledWith(
      'POST',
      '/api/admin/testsite/assets',
    );
    expect(MockXMLHttpRequest.latest?.open).toHaveBeenCalledWith(
      'POST',
      '/api/admin/testsite/assets',
    );
    expect(MockXMLHttpRequest.latest?.setRequestHeader).toHaveBeenCalledWith(
      'X-CMS-Device-Proof',
      'signed-device-proof',
    );
    expect(MockXMLHttpRequest.latest?.withCredentials).toBe(true);
  });

  it('uploads at most three files concurrently', async () => {
    MockXMLHttpRequest.autoComplete = false;
    const user = userEvent.setup();
    const onComplete = vi.fn();
    render(<UploadHarness onComplete={onComplete} fileCount={5} />);

    await user.click(screen.getByRole('button', { name: 'Upload' }));

    await waitFor(() => expect(MockXMLHttpRequest.instances).toHaveLength(3));
    expect(MockXMLHttpRequest.activeRequests).toBe(3);

    MockXMLHttpRequest.instances[0].complete();
    await waitFor(() => expect(MockXMLHttpRequest.instances).toHaveLength(4));
    MockXMLHttpRequest.instances[1].complete();
    await waitFor(() => expect(MockXMLHttpRequest.instances).toHaveLength(5));

    for (const request of MockXMLHttpRequest.instances.slice(2)) {
      request.complete();
    }

    await waitFor(() => expect(onComplete).toHaveBeenCalledTimes(1));
    expect(MockXMLHttpRequest.maxActiveRequests).toBe(3);
    expect(createDeviceProof).toHaveBeenCalledTimes(5);
  });

  it('shares the concurrency limit across overlapping upload batches', async () => {
    MockXMLHttpRequest.autoComplete = false;
    const user = userEvent.setup();
    const onComplete = vi.fn();
    render(<UploadHarness onComplete={onComplete} fileCount={5} />);

    const uploadButton = screen.getByRole('button', { name: 'Upload' });
    await user.click(uploadButton);
    await user.click(uploadButton);

    for (let completed = 0; completed < 10; completed += 1) {
      await waitFor(() =>
        expect(MockXMLHttpRequest.instances).toHaveLength(
          Math.min(completed + 3, 10),
        ),
      );
      expect(MockXMLHttpRequest.activeRequests).toBeLessThanOrEqual(3);
      MockXMLHttpRequest.instances[completed].complete();
    }

    await waitFor(() => expect(onComplete).toHaveBeenCalledTimes(2));
    expect(MockXMLHttpRequest.maxActiveRequests).toBe(3);
    expect(createDeviceProof).toHaveBeenCalledTimes(10);
  });
});
