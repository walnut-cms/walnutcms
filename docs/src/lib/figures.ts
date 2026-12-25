import type { ReactElement } from 'react';
import { staticComponents } from '@/components/mdx-static';
import { BarChart } from '@/components/viz/charts';
import { Figure, Flow, Pipeline } from '@/components/viz/flow';

type PropsOf<T extends (props: never) => unknown> = Parameters<T>[0];

const components = new Map(Object.entries(staticComponents));

/** The text of a diagram or chart, for the Markdown copy of its page. */
export function figureToMarkdown(name: string) {
  const component = components.get(name) as (() => ReactElement) | undefined;
  if (!component) throw new Error(`The Markdown copy of the docs has no text for <${name} />. See src/lib/figures.ts.`);

  const { type, props } = component();
  const { title, caption, text } = props as PropsOf<typeof Figure>;
  const parts = [`**${title}**`, getBody(name, type, props) ?? text];
  if (typeof caption === 'string') parts.push(caption);
  return parts.join('\n\n');
}

function getBody(name: string, type: ReactElement['type'], props: unknown) {
  if (type === Flow) return (props as PropsOf<typeof Flow>).description;
  if (type === Pipeline) {
    const { steps } = props as PropsOf<typeof Pipeline>;
    return steps
      .map(({ title, sub, phase }, index) => `${index + 1}. ${phase ? `${phase}: ` : ''}${title}. ${sub}.`)
      .join('\n');
  }
  if (type === BarChart) {
    const { rows } = props as PropsOf<typeof BarChart>;
    return rows
      .map(({ group, label, display, value }) => `- ${group ? `${group}, ` : ''}${label}: ${display ?? value}`)
      .join('\n');
  }
  if (type === Figure && (props as PropsOf<typeof Figure>).text) return undefined;
  throw new Error(`<${name} /> needs a "text" on its Figure for the Markdown copy of the docs.`);
}
