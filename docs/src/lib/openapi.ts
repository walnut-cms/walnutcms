import path from 'node:path';
import { createOpenAPI } from 'fumadocs-openapi/server';

// The repository contract is shared with the Go route-parity tests.
// Resolve from the docs project directory rather than import.meta.url: the
// build bundles this module, so its own location is not in src/lib.
export const openAPISpecPath = path.join(process.cwd(), '..', 'openapi.yaml');

export const openapi = createOpenAPI({
  input: { walnutcms: openAPISpecPath },
});
