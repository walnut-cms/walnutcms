'use client';

import { createOpenAPIPage } from 'fumadocs-openapi/ui';
import PlaygroundClient from 'fumadocs-openapi/ui/playground/client';
import { createCodeUsageGeneratorRegistry } from 'fumadocs-openapi/requests/generators';
import { registerDefault } from 'fumadocs-openapi/requests/generators/all';
import { ServerField, ServerOverride } from './openapi-server';

export const OpenAPIPage = createOpenAPIPage({
  codeUsages: registerDefault(createCodeUsageGeneratorRegistry()),
  playground: {
    render: () => (
      <div className="flex flex-col gap-2">
        <PlaygroundClient />
        <ServerField />
      </div>
    ),
  },
  content: {
    renderPageLayout: ({ operations, webhooks }) => (
      <ServerOverride>
        {operations?.map((operation) => operation.children)}
        {webhooks?.map((webhook) => webhook.children)}
      </ServerOverride>
    ),
  },
});
