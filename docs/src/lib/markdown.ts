import { figureToMarkdown } from './figures';

/** Absolute links keep working after the text is copied out of the site. */
export function absoluteUrl(path: string) {
  return new URL(path, import.meta.env.SITE).href;
}

const calloutLabels: Record<string, string> = {
  info: 'Note',
  idea: 'Tip',
  success: 'Success',
  warn: 'Warning',
  warning: 'Warning',
  error: 'Caution',
};

/** Turns a page's MDX into Markdown that reads well without the rendered site. */
export function toPlainMarkdown(mdx: string) {
  const lines: string[] = [];
  let fence: string | undefined;
  let quote = false;
  // The link of a card, until the line with its text.
  let card: string | undefined;

  function add(line: string) {
    // One blank line between blocks is enough outside code.
    if (!fence && !line.trim() && !lines.at(-1)?.replace(/^> ?/, '').trim()) return;
    lines.push(quote ? `> ${line}`.trimEnd() : line);
  }

  for (const line of mdx.replaceAll('\r\n', '\n').split('\n')) {
    const marker = line.match(/^\s*(`{3,}|~{3,})/)?.[1];
    if (marker && !fence) {
      add(line);
      fence = marker;
      continue;
    }
    if (fence) {
      add(line);
      if (marker?.startsWith(fence) && line.trim() === marker) fence = undefined;
      continue;
    }

    const callout = line.match(/^\s*<Callout\b([^>]*)>\s*$/);
    if (callout) {
      const type = callout[1].match(/type="([^"]*)"/)?.[1] ?? 'info';
      const title = callout[1].match(/title="([^"]*)"/)?.[1];
      quote = true;
      lines.push(`> **${[calloutLabels[type] ?? 'Note', title].filter(Boolean).join(': ')}**`, '>');
      continue;
    }
    if (/^\s*<\/Callout>\s*$/.test(line)) {
      while (lines.at(-1) === '>') lines.pop();
      quote = false;
      add('');
      continue;
    }

    // Layout tags. The text inside them stays.
    if (/^\s*<\/?(?:Steps?|Cards?)>\s*$/.test(line)) continue;
    const figure = line.match(/^\s*<(\w+)\s*\/>\s*$/)?.[1];
    if (figure) {
      add('');
      lines.push(figureToMarkdown(figure));
      add('');
      continue;
    }

    const cardTag = line.match(/^\s*<Card\b([^>]*)>\s*$/);
    if (cardTag) {
      const title = cardTag[1].match(/title="([^"]*)"/)?.[1];
      const href = cardTag[1].match(/href="([^"]*)"/)?.[1];
      card = `- [${title}](${absoluteUrl(href ?? '/')})`;
      continue;
    }
    if (card && line.trim()) {
      add(`${card}: ${line.trim()}`);
      card = undefined;
      continue;
    }

    add(
      line
        .replace(/<Screenshot\s[^>]*?alt="([^"]*)"[^>]*?\/>/, '[Screenshot: $1]')
        .replace(/^(\s*#{1,6} .*?)(?: \\?\[!toc\])?(?: \[#[^\]]*\])?$/, '$1')
        .replace(/\]\((\/[^)\s]*)\)/g, (_, path: string) => `](${absoluteUrl(path)})`),
    );
  }

  return lines.join('\n').trim();
}
