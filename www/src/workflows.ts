/**
 * One person on two sites. A lobe carries a draft through each site's workflow.
 * It is violet for the steps that person's role allows, and neutral for the ones
 * that somebody else has to take. When it is published it completes the logo.
 */
import { animate, clamp, ease, fillTrack, lobe, place, track, type Palette, type Point, type Track } from './track';

/** Built-in roles, each able to do what the one before it can. */
export const roles = ['Viewer', 'Author', 'Editor'] as const;
export type Role = (typeof roles)[number];
export interface Step { does: 'submit' | 'publish'; needs: Role }
const third = { submit: 'submits', publish: 'publishes' };

export const allowed = ({ needs }: Step, role: Role) => roles.indexOf(role) >= roles.indexOf(needs);
export const caption = (step: Step, role: Role) =>
  allowed(step, role) ? `You ${step.does}` : `An ${step.needs.toLowerCase()} ${third[step.does]}`;

/** The logo at the end of a lane, one of its lobes, and how far that sits from its middle. */
const logo = 32;
const piece = logo * 22 / 48;
const reach = logo * 13 / 48 * Math.SQRT2;
/** Radius of a stage. */
const stop = 16;
/** Seconds: one full round, the fade at its end, the pauses before a step, and the logo's turn. */
const period = 8.2;
const fade = .6;
const pause = { you: .45, other: 1.5 };
const settling = .8;
/** The way the lobe comes in from the left, to its place at the top right of the logo. */
const home = Math.PI * .75;

interface Move { track: Track; begin: number; lasts: number; step?: Step }
interface Lane {
  select: HTMLSelectElement;
  steps: { element: HTMLElement; step: Step }[];
  stages: HTMLElement[];
  points: Point[];
  moves: Move[];
  time: number;
}

export function mountWorkflows(root: HTMLElement) {
  const canvas = root.querySelector('canvas')!;
  const context = canvas.getContext('2d')!;
  if (!context) return;
  const you = root.querySelector<HTMLElement>('.you')!;
  const narrow = matchMedia('(max-width: 850px)');

  const lanes: Lane[] = [...root.querySelectorAll<HTMLElement>('[data-site]')].map((site, i) => ({
    select: site.querySelector('select')!,
    steps: [...site.querySelectorAll<HTMLElement>('[data-does]')]
      .map(element => ({ element, step: { does: element.dataset.does as Step['does'], needs: element.dataset.needs as Role } })),
    stages: [...site.querySelectorAll<HTMLElement>('[data-stage]')],
    points: [], moves: [], time: -.3 - i * .7,
  }));
  const roleOf = (lane: Lane) => lane.select.value as Role;
  const isYours = (lane: Lane, { step }: Move) => !step || allowed(step, roleOf(lane));

  /** Work out when each move starts. The draft waits longer for somebody else. */
  function schedule(lane: Lane) {
    let at = 0;
    for (const move of lane.moves) {
      if (move.step) at += isYours(lane, move) ? pause.you : pause.other;
      move.begin = at;
      move.lasts = .7 + move.track.length / 560;
      at += move.lasts;
    }
  }

  function layout(area: DOMRect) {
    const box = (element: Element) => {
      const r = element.getBoundingClientRect();
      return { x: r.left - area.left + r.width / 2, y: r.top - area.top + r.height / 2, r: r.width / 2 };
    };
    const person = box(you);
    for (const lane of lanes) {
      lane.points = lane.stages.map(stage => {
        const { x, y } = box(stage);
        return [x, Math.round(y)];
      });
      const [first, ...others] = lane.points;
      const turn = (person.x + person.r + first[0] - stop) / 2;
      const arrive: Point[] = narrow.matches
        ? [[person.x, person.y], [person.x, first[1]], first]
        : [[person.x, person.y], [turn, person.y], [turn, first[1]], first];
      lane.moves = [
        { track: track(26, ...arrive), begin: 0, lasts: 1 },
        ...others.map((point, k): Move => {
          const from = lane.points[k];
          const last = k === others.length - 1;
          return { track: track(0, from, [point[0] - (last ? reach : 0), point[1]]), begin: 0, lasts: 1, step: lane.steps[k].step };
        }),
      ];
      schedule(lane);
    }
  }

  /** Three lobes of the logo around a point, with room on the left for the fourth. */
  function rest([x, y]: Point, turned: number) {
    for (let k = 0; k < 3; k++) {
      const side = turned + k * Math.PI / 2 - Math.PI / 2;
      lobe(context, x + Math.cos(side) * reach, y + Math.sin(side) * reach, piece, side + Math.PI);
    }
  }

  function drawLane(lane: Lane, { ink, page, line, accent }: Palette) {
    const { moves, points, time } = lane;
    const shown = 1 - clamp((time - (period - fade)) / fade);
    const colourOf = (move: Move) => isYours(lane, move) ? accent : ink;
    const progress = moves.map(({ begin, lasts }) => ease(clamp((time - begin) / lasts)));
    const end = points[points.length - 1];

    context.lineWidth = 2;
    context.strokeStyle = line;
    for (const move of moves) context.stroke(move.track.path);
    context.globalAlpha = shown;
    moves.forEach((move, k) => {
      context.strokeStyle = colourOf(move);
      fillTrack(context, move.track, move.track.length * progress[k]);
    });
    context.globalAlpha = 1;

    points.slice(0, -1).forEach(([x, y], k) => {
      const arrived = moves[k].begin + moves[k].lasts;
      const ring = (colour: string, alpha: number, part = 1) => {
        context.globalAlpha = alpha;
        context.strokeStyle = colour;
        context.beginPath();
        context.arc(x, y, stop - 1, -Math.PI / 2, -Math.PI / 2 + Math.PI * 2 * part);
        context.stroke();
        context.globalAlpha = 1;
      };
      context.fillStyle = page;
      context.beginPath();
      context.arc(x, y, stop, 0, Math.PI * 2);
      context.fill();
      ring(line, 1);
      if (progress[k] < 1) return;
      // The draft sits here until somebody with the right role picks it up.
      if (isYours(lane, moves[k + 1]) || progress[k + 1]) ring(colourOf(moves[k + 1]), clamp((time - arrived) / .3) * shown);
      else ring(ink, 1, clamp((time - arrived) / pause.other));
    });

    // The logo waits for its last lobe, then turns upright with it. At the end it
    // is gone before the next one waits, because the two stand at different angles.
    const final = moves[moves.length - 1];
    const live = clamp((time - final.begin - final.lasts) / settling);
    const turned = home * (1 - (1 - live) ** 4);
    context.fillStyle = page;
    context.beginPath();
    context.arc(...end, reach + piece * .4, 0, Math.PI * 2);
    context.fill();
    context.fillStyle = line;
    context.globalAlpha = live ? clamp(1 - shown * 2) : 1;
    rest(end, 0);
    if (live) {
      const whole = clamp(shown * 2 - 1);
      context.globalAlpha = whole * (1 - clamp(live * 3));
      rest(end, turned);
      context.globalAlpha = whole * clamp(live * 3);
      context.fillStyle = ink;
      rest(end, turned);
      context.globalAlpha = whole;
      const side = Math.PI + turned;
      const at = [end[0] + Math.cos(side) * reach, end[1] + Math.sin(side) * reach] as const;
      context.fillStyle = colourOf(final);
      lobe(context, ...at, piece, turned);
      context.globalAlpha = whole * clamp(live * 3);
      context.fillStyle = accent;
      lobe(context, ...at, piece, turned);
    }
    context.globalAlpha = 1;

    // The draft, on its way or waiting at a stage.
    if (time > 0 && !live) {
      const now = moves.findLastIndex(({ begin }) => time >= begin);
      const { x, y, angle } = place(moves[now].track, moves[now].track.length * progress[now]);
      context.fillStyle = colourOf(moves[now]);
      context.globalAlpha = clamp(time / .2);
      lobe(context, x, y, piece, angle);
      context.globalAlpha = 1;
    }

    lane.stages.forEach((stage, k) => stage.toggleAttribute('data-reached', progress[k] === 1 && shown === 1));
    lane.steps.forEach(({ element }, k) => element.toggleAttribute('data-taken', progress[k + 1] > 0 && shown === 1));
  }

  const update = animate(root, canvas, {
    layout,
    draw: palette => lanes.forEach(lane => drawLane(lane, palette)),
    advance(step) {
      for (const lane of lanes) {
        lane.time += step;
        if (lane.time >= period) lane.time -= period;
      }
    },
    settle() {
      for (const lane of lanes) lane.time = period - fade;
    },
  });

  for (const lane of lanes) {
    const change = () => {
      for (const { element, step } of lane.steps) {
        element.textContent = caption(step, roleOf(lane));
        element.toggleAttribute('data-you', allowed(step, roleOf(lane)));
      }
      schedule(lane);
    };
    lane.select.addEventListener('change', () => {
      change();
      // You are signed in already, so pick up from the draft.
      lane.time = lane.moves[0].lasts - .01;
      update();
    });
    // The browser may restore a choice from an earlier visit.
    change();
  }
}
