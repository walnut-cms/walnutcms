import { DocsBody } from 'fumadocs-ui/layouts/docs/page';
import defaultMdxComponents from 'fumadocs-ui/mdx';
import { Screenshot } from './screenshot';

/** MDX components that run in the browser. Put everything else in mdx-static.tsx. */
export default {
  ...defaultMdxComponents,
  Screenshot,
  wrapper: DocsBody,
};
