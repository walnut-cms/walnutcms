import { parseAst, type Plugin } from 'vite';

// Every Phosphor icon ships its drawing in six weights, whichever are used.
const UNUSED_WEIGHTS = ['duotone', 'light', 'thin'];

const ICON_DEFINITION = /@phosphor-icons[\\/]react[\\/]dist[\\/]defs[\\/]/u;
const UNUSED_WEIGHT_PROP = new RegExp(
  `\\bweight\\s*[=:]\\s*\\{?\\s*["'](${UNUSED_WEIGHTS.join('|')})["']`,
  'u',
);

/**
 * Drops the icon weights the dashboard does not use, which is about two
 * thirds of the icon code. Asking for a dropped weight fails the build, since
 * the icon would render blank.
 */
export function dropUnusedIconWeights(): Plugin {
  return {
    name: 'drop-unused-icon-weights',
    apply: 'build',
    enforce: 'pre',
    transform(code, id) {
      if (!id.includes('node_modules')) {
        const used = code.match(UNUSED_WEIGHT_PROP);
        if (used) {
          this.error(
            `The "${used[1]}" icon weight is dropped from the build; see vite/iconWeights.ts.`,
          );
        }
        return null;
      }
      return ICON_DEFINITION.test(id) ? withoutUnusedWeights(code) : null;
    },
  };
}

/** Removes the unused entries of a definition's `new Map([["bold", …], …])`. */
function withoutUnusedWeights(code: string) {
  for (const statement of parseAst(code).body) {
    if (statement.type !== 'VariableDeclaration') continue;
    const init = statement.declarations[0]?.init;
    if (init?.type !== 'NewExpression') continue;
    const weights = init.arguments[0];
    if (weights?.type !== 'ArrayExpression') continue;
    const kept = weights.elements.filter((entry) => {
      const name =
        entry?.type === 'ArrayExpression' ? entry.elements[0] : undefined;
      return !(
        name?.type === 'Literal' && UNUSED_WEIGHTS.includes(String(name.value))
      );
    });
    const entries = kept.map(
      (entry) => entry && code.slice(entry.start, entry.end),
    );
    return {
      code: `${code.slice(0, weights.start)}[${entries.join(',')}]${code.slice(weights.end)}`,
      map: null,
    };
  }
  return null;
}
