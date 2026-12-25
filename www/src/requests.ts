/**
 * Requests from an AI app. Each is a lobe on the track of the permission it
 * needs. An open gate lets it through to a tool and turns it violet. At a closed
 * gate it stops and waits.
 */
import { animate, clamp, lobe, place, track, type Palette, type Track } from './track';

interface Request {
  tool: number;
  /** Distance travelled, and whether it has been let through. */
  at: number;
  past: boolean;
}
interface Gate {
  input: HTMLInputElement;
  label: HTMLElement;
  tools: HTMLElement[];
  /** From the app to the gate, and from the gate to each tool. */
  before: Track;
  after: Track[];
  requests: Request[];
  open: number;
  wait: number;
  next: number;
}

const piece = 16;
const speed = 250;
/** Where the first request stops before a closed gate, the room for each one behind it, and how many wait. */
const hold = 27 + 14;
const queue = 19;
const most = 3;

export function mountRequests(root: HTMLElement) {
  const canvas = root.querySelector('canvas')!;
  const context = canvas.getContext('2d')!;
  if (!context) return;
  const source = root.querySelector<HTMLElement>('.source')!;
  const narrow = matchMedia('(max-width: 860px)');
  const nowhere = track(0, [0, 0], [1, 0]);

  const gates: Gate[] = [...root.querySelectorAll<HTMLElement>('[data-gate]')].map((row, i) => {
    const input = row.querySelector('input')!;
    return {
      input, label: row.querySelector('label')!, tools: [...row.querySelectorAll<HTMLElement>('[data-tool]')],
      before: nowhere, after: [], requests: [], open: Number(input.checked), wait: .2 + (i * 3 % 7) * .45, next: 0,
    };
  });

  function layout(area: DOMRect) {
    const box = (element: Element) => {
      const r = element.getBoundingClientRect();
      return { left: r.left - area.left, right: r.right - area.left, top: r.top - area.top, x: r.left - area.left + r.width / 2, y: Math.round(r.top - area.top + r.height / 2), width: r.width };
    };
    // Level with the nearest gate, so the track to that one runs straight.
    source.style.translate = '';
    const app = box(source);
    if (!narrow.matches) {
      const level = gates.map(({ input }) => box(input).y).reduce((a, b) => Math.abs(b - app.y) < Math.abs(a - app.y) ? b : a);
      source.style.translate = `0 ${level - app.y}px`;
      app.y = level;
    }
    for (const gate of gates) {
      const label = box(gate.label);
      const toggle = box(gate.input);
      if (narrow.matches) {
        // Down the left side from the app, with a branch for each gate.
        const x = app.left + 18;
        gate.before = track(20, [x, app.top + 18], [x, toggle.y], [toggle.x, toggle.y]);
        gate.after = [];
        continue;
      }
      const turn = Math.round((app.right + label.left) / 2);
      gate.before = track(26, [app.x, app.y], [turn, app.y], [turn, toggle.y], [toggle.x, toggle.y]);
      gate.after = gate.tools.map(tool => {
        const end = box(tool);
        const fork = Math.round((toggle.right + end.left) / 2) - 2;
        // A tool level with its gate is reached in a straight line.
        const y = Math.abs(end.y - toggle.y) < 4 ? toggle.y : end.y;
        return track(14, [toggle.x, toggle.y], [fork, toggle.y], [fork, y], [end.left - 16, y]);
      });
    }
  }

  function draw({ ink, line, accent }: Palette) {
    context.lineWidth = 2;
    context.strokeStyle = line;
    for (const { before, after } of gates) {
      context.stroke(before.path);
      for (const { path } of after) context.stroke(path);
    }
    context.strokeStyle = accent;
    for (const { after, open } of gates) {
      context.globalAlpha = open;
      for (const { path } of after) context.stroke(path);
    }
    for (const { before, after, requests } of gates) {
      for (const { at, past, tool } of requests) {
        const route = past && after[tool] ? after[tool] : before;
        const distance = route === before ? at : at - before.length;
        const { x, y, angle } = place(route, distance);
        // Grow out of the app, and shrink into the tool.
        const size = piece * clamp((at - 40) / 40) * (past ? clamp((route.length - distance + 4) / 12) : 1);
        context.globalAlpha = 1;
        context.fillStyle = past ? accent : ink;
        lobe(context, x, y, size, angle);
      }
    }
    context.globalAlpha = 1;
  }

  function advance(step: number) {
    for (const gate of gates) {
      const { before, after, tools, input } = gate;
      const target = Number(input.checked);
      gate.open += (target - gate.open) * (1 - Math.exp(-step * 9));
      gate.wait -= step;
      const waiting = gate.requests.filter(({ past }) => !past).length;
      if (gate.wait <= 0 && waiting < most) {
        gate.requests.push({ tool: gate.next++ % tools.length, at: 0, past: false });
        gate.wait = (tools.length > 1 ? 1.5 : 2.6) + Math.random() * 1.8;
      }
      let ahead = 0;
      gate.requests = gate.requests.filter(request => {
        const { past, tool } = request;
        const stop = before.length - hold - ahead * queue;
        if (!past) ahead++;
        // Too late to stop once it is at the switch.
        if (past || input.checked || request.at > before.length - 30) request.at += speed * step;
        else request.at += Math.min(speed * step, Math.max(0, stop - request.at) * Math.min(1, step * 9));
        if (!past && request.at >= before.length) request.past = true;
        const end = before.length + (after[tool]?.length ?? 0);
        if (request.at < end) return true;
        arrive(tools[tool]);
        return false;
      });
    }
  }

  function arrive(tool: HTMLElement) {
    const { color } = getComputedStyle(tool);
    tool.animate([{ color: getComputedStyle(root).getPropertyValue('--purple') }, { color }], { duration: 1100, easing: 'ease-out' });
  }

  /** One request on its way to every open gate, and a queue at the closed ones. */
  function settle() {
    for (const gate of gates) {
      const { before, input } = gate;
      gate.open = Number(input.checked);
      gate.requests = input.checked
        ? [{ tool: 0, at: before.length - 90, past: false }]
        : Array.from({ length: most }, (_, i) => ({ tool: 0, at: before.length - hold - i * queue, past: false }));
    }
  }

  const update = animate(root, canvas, { layout, advance, draw, settle });
  root.addEventListener('change', update);
}
