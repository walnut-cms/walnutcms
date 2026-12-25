'use client';

import { type ReactNode, useEffect, useId, useMemo, useRef, useState } from 'react';
import { type OperationObject, useOpenAPI, useServer } from 'fumadocs-openapi';
import { OperationProvider } from 'fumadocs-openapi/operation';
import { buttonVariants } from 'fumadocs-ui/components/ui/button';
import { normalizeServerUrl, setCustomServer, useCustomServer } from '@/lib/custom-server';

/** Points the endpoints under it at the reader's own server instead of the contract's. */
export function ServerOverride({ children }: { children: ReactNode }) {
  const contractServers = useOpenAPI().doc.dereferenced.servers;
  const customUrl = useCustomServer();

  const operation = useMemo<OperationObject>(
    () => ({
      responses: {},
      servers: customUrl
        ? [{ url: customUrl, description: 'Your custom server' }]
        : (contractServers ?? []).map((server) => ({
            ...server,
            description: [server.description, 'Set your own below the endpoint on this page.']
              .filter(Boolean)
              .join('. '),
          })),
    }),
    [contractServers, customUrl],
  );

  // An operation's own `servers` is the public way to replace the server list.
  // Editing the document instead would rebuild every operation on the page and
  // discard what the reader has typed into the playground.
  return (
    <OperationProvider type="webhook" path="/" method="get" operation={operation} pathItem={{}}>
      <ServerSelection />
      {children}
    </OperationProvider>
  );
}

function ServerSelection() {
  const { servers, server, setServer } = useServer();

  useEffect(() => {
    if (servers?.some((item) => item.url === server?.url)) return;
    const fallback = servers?.[0]?.url;
    if (fallback) setServer(fallback);
  }, [servers, server, setServer]);

  return null;
}

export function ServerField() {
  const { server } = useServer();
  const customUrl = useCustomServer();
  const [draft, setDraft] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);
  const toggleRef = useRef<HTMLButtonElement>(null);
  const id = useId();
  const editing = draft !== null;

  function close() {
    setDraft(null);
    setInvalid(false);
    toggleRef.current?.focus();
  }

  function apply() {
    const url = normalizeServerUrl(draft ?? '');
    if (!url) {
      setInvalid(true);
      return;
    }
    setCustomServer(url);
    close();
  }

  const linkClass =
    'shrink-0 font-medium text-fd-foreground underline underline-offset-4 decoration-fd-border hover:decoration-fd-foreground';

  return (
    <div className="not-prose px-3.5 text-xs text-fd-muted-foreground">
      <div className="flex min-w-0 items-center gap-3">
        <span className="min-w-0 truncate">
          Server: <span className="font-mono">{server?.url ?? 'not set'}</span>
        </span>
        <button
          ref={toggleRef}
          type="button"
          aria-expanded={editing}
          className={linkClass}
          onClick={() => (editing ? close() : setDraft(customUrl ?? ''))}
        >
          {editing ? 'Cancel' : 'Change'}
        </button>
        {customUrl && !editing ? (
          <button
            type="button"
            className={linkClass}
            onClick={() => {
              setCustomServer(null);
              toggleRef.current?.focus();
            }}
          >
            Reset
          </button>
        ) : null}
      </div>
      {editing ? (
        <form
          noValidate
          className="mt-2"
          onSubmit={(event) => {
            event.preventDefault();
            apply();
          }}
          onKeyDown={(event) => {
            if (event.key === 'Escape') close();
          }}
        >
          <div className="flex items-center gap-2">
            <input
              autoFocus
              type="url"
              aria-label="Server URL"
              aria-invalid={invalid}
              aria-describedby={invalid ? `${id}-error` : undefined}
              autoComplete="url"
              spellCheck={false}
              placeholder="https://cms.example.com"
              value={draft}
              onChange={(event) => {
                setDraft(event.target.value);
                setInvalid(false);
              }}
              className="h-8 min-w-0 flex-1 rounded-md border bg-fd-secondary px-2 font-mono text-[0.8125rem] text-fd-secondary-foreground outline-none placeholder:text-fd-muted-foreground focus-visible:ring-2 focus-visible:ring-fd-ring"
            />
            <button type="submit" className={buttonVariants({ variant: 'primary', size: 'sm' })}>
              Apply
            </button>
          </div>
          {invalid ? (
            <p id={`${id}-error`} role="alert" className="mt-2 text-fd-error">
              Enter a full http or https URL without a query string, such as https://cms.example.com.
            </p>
          ) : null}
        </form>
      ) : null}
    </div>
  );
}
