/**
 * What the animated diagrams share: tracks with round corners, the logo's lobe
 * that travels along them pointing where it goes, and the loop that runs them.
 */
export type Point = readonly [x: number, y: number];
export interface Track { points: Point[]; path: Path2D; starts: number[]; length: number }
/** Colours from the page, by the name of their CSS variable. */
export type Palette = Record<'ink' | 'page' | 'line' | 'accent', string>;

export const clamp = (t: number) => Math.min(1, Math.max(0, t));
export const ease = (t: number) => t < .5 ? 4 * t ** 3 : 1 - (2 - 2 * t) ** 3 / 2;

const same = (a: Point, b: Point) => Math.abs(a[0] - b[0]) < .01 && Math.abs(a[1] - b[1]) < .01;

/** A track through right-angled corners, each rounded by up to `radius`. */
export function track(radius: number, ...stops: Point[]): Track {
  const corners = stops.filter((stop, i) => !i || !same(stop, stops[i - 1]));
  const points: Point[] = [corners[0]];
  for (let i = 1; i < corners.length - 1; i++) {
    const [before, [x, y], after] = [corners[i - 1], corners[i], corners[i + 1]];
    const into = Math.hypot(x - before[0], y - before[1]);
    const out = Math.hypot(after[0] - x, after[1] - y);
    const [ax, ay] = [(x - before[0]) / into, (y - before[1]) / into];
    const [bx, by] = [(after[0] - x) / out, (after[1] - y) / out];
    if (Math.abs(ax * by - ay * bx) < .01) continue;
    // The first and last runs have one corner. The others share theirs with the next.
    const r = Math.min(radius, i === 1 ? into : into / 2, i === corners.length - 2 ? out : out / 2);
    const steps = 14;
    for (let k = 0; k <= steps; k++) {
      const [across, along] = [1 - Math.cos(k / steps * Math.PI / 2), 1 - Math.sin(k / steps * Math.PI / 2)];
      points.push([x - ax * r * along + bx * r * across, y - ay * r * along + by * r * across]);
    }
  }
  if (corners.length > 1) points.push(corners[corners.length - 1]);

  const path = new Path2D();
  const starts = [0];
  points.forEach(([x, y], i) => {
    if (!i) return path.moveTo(x, y);
    path.lineTo(x, y);
    starts.push(starts[i - 1] + Math.hypot(x - points[i - 1][0], y - points[i - 1][1]));
  });
  return { points, path, starts, length: starts[starts.length - 1] };
}

/** The point a distance along the track, and the direction it runs there. */
export function place({ points, starts, length }: Track, distance: number) {
  const at = Math.min(length, Math.max(0, distance));
  let i = 1;
  while (i < points.length - 1 && starts[i] < at) i++;
  const [a, b] = [points[i - 1], points[i]];
  const t = clamp((at - starts[i - 1]) / (starts[i] - starts[i - 1] || 1));
  return { x: a[0] + (b[0] - a[0]) * t, y: a[1] + (b[1] - a[1]) * t, angle: Math.atan2(b[1] - a[1], b[0] - a[0]) };
}

/** Fill the first part of a track, up to a distance. */
export function fillTrack(context: CanvasRenderingContext2D, { path, length }: Track, distance: number) {
  if (distance <= 0) return;
  context.setLineDash([distance, length + 1]);
  context.stroke(path);
  context.setLineDash([]);
}

/** One lobe of the logo: a circle with a single square corner, which points along `angle`. */
export function lobe(context: CanvasRenderingContext2D, x: number, y: number, size: number, angle: number) {
  const r = size / 2;
  const corner = r * .18;
  context.save();
  context.translate(x, y);
  context.rotate(angle - Math.PI / 4);
  context.beginPath();
  context.arc(0, 0, r, Math.PI / 2, Math.PI * 2);
  context.lineTo(r, r - corner);
  context.arcTo(r, r, r - corner, r, corner);
  context.closePath();
  context.fill();
  context.restore();
}

interface Scene {
  /** Measure the page. `area` is the canvas. */
  layout(area: DOMRect): void;
  /** Move everything on by `step` seconds. */
  advance(step: number): void;
  /** Go straight to a state worth showing without motion. */
  settle(): void;
  draw(palette: Palette): void;
}

/**
 * Runs a scene while it is on screen, and holds it still off screen or when the
 * visitor prefers less motion. Call the returned function to redraw it.
 */
export function animate(root: HTMLElement, canvas: HTMLCanvasElement, scene: Scene) {
  const still = matchMedia('(prefers-reduced-motion: reduce)');
  const context = canvas.getContext('2d')!;
  let palette: Palette;
  let size = { width: 0, height: 0 };
  let visible = false;
  let frame = 0;
  let last = 0;

  function colours() {
    const style = getComputedStyle(root);
    const read = (name: string) => style.getPropertyValue(name).trim();
    palette = { ink: read('--ink'), page: read('--page'), line: read('--frame-line'), accent: read('--purple') };
  }
  function layout() {
    const area = canvas.getBoundingClientRect();
    const ratio = Math.min(window.devicePixelRatio, 2);
    size = area;
    canvas.width = Math.round(area.width * ratio);
    canvas.height = Math.round(area.height * ratio);
    context.setTransform(ratio, 0, 0, ratio, 0, 0);
    scene.layout(area);
  }
  function draw() {
    context.clearRect(0, 0, size.width, size.height);
    scene.draw(palette);
  }
  function tick(now: number) {
    scene.advance(Math.min((now - last) / 1000, .05));
    last = now;
    draw();
    frame = requestAnimationFrame(tick);
  }
  function update() {
    cancelAnimationFrame(frame);
    if (visible && !still.matches) {
      last = performance.now();
      frame = requestAnimationFrame(tick);
      return;
    }
    if (still.matches) scene.settle();
    draw();
  }

  new ResizeObserver(() => { layout(); update(); }).observe(root);
  new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; update(); }).observe(root);
  new MutationObserver(() => { colours(); update(); }).observe(document.documentElement, { attributeFilter: ['data-theme'] });
  still.addEventListener('change', update);
  document.fonts.ready.then(() => { layout(); update(); });
  colours();
  layout();
  update();
  return update;
}
