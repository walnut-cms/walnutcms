import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, vi } from 'vitest';
import { initI18nForTests } from '@/i18n';
import { resetMockState } from './handlers';
import { server } from './server';

initI18nForTests();

vi.mock('sonner', () => ({
  Toaster() {
    return null;
  },
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
  },
}));

// Node's BroadcastChannel reaches every worker thread, so test files running
// in parallel would receive each other's messages. Each worker gets its own.
class WorkerBroadcastChannel extends EventTarget {
  static readonly open = new Set<WorkerBroadcastChannel>();
  onmessage: ((event: MessageEvent) => void) | null = null;

  readonly name: string;

  constructor(name: string) {
    super();
    this.name = name;
    WorkerBroadcastChannel.open.add(this);
  }

  postMessage(data: unknown) {
    for (const channel of WorkerBroadcastChannel.open) {
      if (channel === this || channel.name !== this.name) continue;
      setTimeout(() => {
        if (!WorkerBroadcastChannel.open.has(channel)) return;
        const event = new MessageEvent('message', { data });
        channel.dispatchEvent(event);
        channel.onmessage?.(event);
      });
    }
  }

  close() {
    WorkerBroadcastChannel.open.delete(this);
  }
}

vi.stubGlobal('BroadcastChannel', WorkerBroadcastChannel);

beforeAll(() => {
  server.listen({ onUnhandledRequest: 'error' });

  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: query.includes('dark'),
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  });

  Object.defineProperty(window, 'ResizeObserver', {
    writable: true,
    value: class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  });

  // jsdom has no layout, so it leaves this out; cmdk scrolls the selected
  // option into view as the arrow keys move.
  Element.prototype.scrollIntoView ??= vi.fn();

  URL.createObjectURL = vi.fn(() => 'blob:test');
  URL.revokeObjectURL = vi.fn();
  window.confirm = vi.fn(() => true);
});

afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetMockState();
  localStorage.clear();
  sessionStorage.clear();
  vi.clearAllMocks();
});

afterAll(() => {
  server.close();
});
