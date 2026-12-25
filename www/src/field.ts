/**
 * A field of the logo's lobes, drawn on the GPU as a halftone. Where there is
 * room, the small lobes make up one large logo: one CMS, many sites. One of its
 * lobes is lit, and each turn that sweeps the field lights the next one. The
 * field keeps clear of the section's words and of what stands in front.
 */
const vertex = 'attribute vec2 p; void main() { gl_Position = vec4(p, 0., 1.); }';
const fragment = `#ifdef GL_FRAGMENT_PRECISION_HIGH
precision highp float;
#else
precision mediump float;
#endif
uniform vec2 size;      // canvas, CSS px
uniform float ratio;    // device px per CSS px
uniform float time;
uniform float cell;     // CSS px from one lobe to the next
uniform vec4 front;     // what stands in front: centre and half size, CSS px, y down
uniform vec4 quiet;     // the words: centre and half size
uniform vec3 pointer;   // position, strength
uniform vec3 sweep;     // where the turn started, and how far it has spread
uniform float turns;    // quarter turns made before this one
uniform vec4 logo;      // centre and size of the large logo, 0 for none, and which lobe is lit
uniform vec2 fade;      // where the field ends, and the height it takes to get there
uniform float reveal;
uniform vec3 ink;
uniform vec3 accent;
uniform float strength; // opacity of a lobe that is not live

float hash(vec2 p){ p = fract(p * vec2(123.34, 456.21)); p += dot(p, p + 45.32); return fract(p.x * p.y); }
float noise(vec2 p){
  vec2 i = floor(p), f = fract(p); f = f*f*(3.-2.*f);
  return mix(mix(hash(i), hash(i+vec2(1,0)), f.x), mix(hash(i+vec2(0,1)), hash(i+vec2(1,1)), f.x), f.y);
}
// Distance to a lobe of half size h: a circle with one square corner, at +x +y.
float lobe(vec2 p, float h){
  float r = p.x > 0. && p.y > 0. ? h * .18 : h;
  vec2 q = abs(p) - h + r;
  return min(max(q.x, q.y), 0.) + length(max(q, 0.)) - r;
}
float outside(vec2 p, vec4 box){ return length(max(abs(p - box.xy) - box.zw, 0.)); }

void main(){
  vec2 px = vec2(gl_FragCoord.x, size.y * ratio - gl_FragCoord.y) / ratio;
  gl_FragColor = vec4(0.);
  // Skip what is covered and what has faded out: about half the canvas.
  if (all(lessThan(abs(px - front.xy), front.zw - 14.)) || px.y > fade.x) return;

  // Two by two blocks line up with the logo, or with the corner of what stands in front.
  vec2 corner = logo.z > 0. ? logo.xy + cell : front.xy - front.zw;
  vec2 id = floor((px - corner) / cell);
  vec2 at = corner + (id + .5) * cell;
  vec2 part = mod(id, 2.);
  // Quarter turns that point each lobe's corner at the middle of its block.
  float turn = part.y < .5 ? part.x : 3. - part.x;

  // How much room there is here: none at the words, all of it away from them.
  float room = sqrt(smoothstep(8., 400., outside(at, quiet))
    * smoothstep(30., 210., at.y) * smoothstep(0., fade.y, fade.x - at.y));

  // Swell slowly. Away from the crests a lobe is only a dot.
  vec2 q = at * .0034;
  float swell = noise(q + vec2(time * .05, -time * .028)) * .68 + noise(q * 2.3 + 7. - time * .04) * .32;
  swell = smoothstep(.24, .72, swell);
  float scale = room * (.2 + (logo.z > 0. ? .45 : .95) * swell);

  // The turn spreads outwards, and lifts the lobes it is passing.
  float turned = clamp((sweep.z - distance(at, sweep.xy)) / 260., 0., 1.);
  turned = turned * turned * (3. - 2. * turned);
  float crest = sin(turned * 3.1416);
  // Some lobes catch the colour as it goes by.
  float lit = crest * step(.7, hash(id + 5.)) * .8;
  float body = 0.;

  if (logo.z > 0.) {
    vec2 g = at - logo.xy;
    // Clockwise from the top right.
    float which = g.x > 0. ? (g.y < 0. ? 0. : 1.) : (g.y > 0. ? 2. : 3.);
    // Half sizes: 12 of the 26 cells for a lobe, and 2 between them.
    float d = lobe(vec2(7. * cell) - abs(g), 6. * cell);
    body = smoothstep(.45, -.75, d / cell);
    // Quieter just outside, so the shape stands on its own.
    scale *= mix(1., .45, smoothstep(150., 0., d));
    scale = mix(scale, .84 + .16 * swell, body);
    float now = step(abs(which - logo.w), .5);
    float next = step(abs(which - mod(logo.w + 1., 4.)), .5);
    lit = mix(lit, mix(now, next, turned), body);
  }
  scale += .42 * crest * mix(room, -.8, body);

  vec2 m = at - pointer.xy;
  float near = exp(-dot(m, m) / 5200.) * pointer.z;
  scale += near * mix(.6 * room, -.5, body);

  float grow = reveal * 2.1 - distance(at, vec2(size.x * .86, size.y * .16)) / size.x;
  scale = min(scale, 1.) * smoothstep(0., .55, grow);
  if (scale < .06) return;

  float a = (turn + turns + turned) * 1.5707963;
  vec2 p = px - at;
  p = vec2(p.x * cos(a) + p.y * sin(a), p.y * cos(a) - p.x * sin(a));
  float shape = clamp(.5 - lobe(p, cell * .44 * scale) * ratio, 0., 1.);

  float tone = strength * mix((.55 + .45 * hash(id)) * smoothstep(0., .5, scale), 1.5, body);
  gl_FragColor = vec4(mix(ink, accent, lit), 1.) * shape * mix(tone, 1., lit);
}`;

const uniforms = [
  'size', 'ratio', 'time', 'cell', 'front', 'quiet', 'pointer', 'sweep', 'turns',
  'logo', 'fade', 'reveal', 'ink', 'accent', 'strength',
] as const;
type Uniforms = Record<(typeof uniforms)[number], WebGLUniformLocation | null>;

const maxPixels = 2_600_000;
/** Frames to average before deciding whether this device keeps up. */
const sample = 40;
const slowFrame = 1 / 32;
/** Where a still frame is taken, and where the animation starts. */
const startTime = 20;
/** Pixels per second a turn spreads, and the seconds of rest before one starts by itself. */
const spread = 950;
const rest = 9;
/** Small lobes across the large logo. */
const across = 26;

function compile(gl: WebGLRenderingContext) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]] as const) {
    const shader = gl.createShader(type)!;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
  }
  gl.bindAttribLocation(program, 0, 'p');
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return null;
  gl.useProgram(program);
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
  return Object.fromEntries(uniforms.map(name => [name, gl.getUniformLocation(program, name)])) as Uniforms;
}

export function mountField(canvas: HTMLCanvasElement) {
  const scene = canvas.closest<HTMLElement>('[data-field-scene]')!;
  const front = scene.querySelector('[data-field-front]')!;
  const quiet = scene.querySelector('[data-field-quiet]')!;
  const hasLogo = canvas.dataset.logo !== undefined;
  const gl = canvas.getContext('webgl', { alpha: true, antialias: false, powerPreference: 'low-power' });
  if (!gl) return;
  let at = compile(gl);
  if (!at) return;

  const still = matchMedia('(prefers-reduced-motion: reduce)');
  const pointer = { x: 0, y: 0, targetX: 0, targetY: 0, strength: 0, target: 0 };
  // A turn starts at the top left of what stands in front.
  const sweep = { x: 0, y: 0, reach: 0, turns: 0, wait: rest / 2 };
  const logo = { x: 0, y: 0, size: 0 };
  let width = 0;
  let height = 0;
  let time = startTime;
  let last = 0;
  let reveal = still.matches ? 1 : 0;
  let visible = false;
  let frame = 0;
  // Slow devices get fewer pixels first, then a still picture.
  let quality = 1;
  let stopped = false;
  let frames = 0;
  let spent = 0;

  /** Centre and half size of an element, in canvas pixels. */
  function box(element: Element, padX = 0, padY = padX) {
    const area = canvas.getBoundingClientRect();
    const r = element.getBoundingClientRect();
    return [r.x - area.x + r.width / 2, r.y - area.y + r.height / 2, r.width / 2 + padX, r.height / 2 + padY] as const;
  }

  function colours() {
    const style = getComputedStyle(canvas);
    const read = (name: string) => style.getPropertyValue(name).trim();
    for (const [uniform, name] of [['ink', '--ink'], ['accent', '--mark']] as const) {
      const [r, g, b] = [1, 3, 5].map(i => parseInt(read(name).slice(i, i + 2), 16) / 255);
      gl!.uniform3f(at![uniform], r, g, b);
    }
    gl!.uniform1f(at!.strength, Number(read('--field')));
  }

  function measure() {
    const area = canvas.getBoundingClientRect();
    width = area.width;
    height = area.height;
    if (!width || !height) return;
    const ratio = Math.min(window.devicePixelRatio, 2, Math.sqrt(maxPixels / (width * height))) * quality;
    canvas.width = Math.round(width * ratio);
    canvas.height = Math.round(height * ratio);
    gl!.viewport(0, 0, canvas.width, canvas.height);
    gl!.uniform1f(at!.ratio, canvas.width / width);
    gl!.uniform2f(at!.size, width, height);
    const [x, y, w, h] = box(front);
    gl!.uniform4f(at!.front, x, y, w, h);
    gl!.uniform4f(at!.quiet, ...box(quiet));
    // The logo stands beside the words, level with the right edge of what is in front.
    const words = box(quiet);
    const left = words[0] + words[2];
    const right = x + w;
    const top = document.querySelector('header')!.offsetHeight;
    const bottom = y - h;
    logo.size = hasLogo ? Math.min((right - left) * .74, (bottom - top) * .8, 460) : 0;
    if (logo.size < 230) logo.size = 0;
    logo.x = Math.round(right - logo.size / 2);
    logo.y = Math.round((top + bottom) / 2);
    gl!.uniform1f(at!.cell, logo.size ? logo.size / across : width < 700 ? 22 : 34);
    sweep.x = x - w * .8;
    sweep.y = y - h * .85;
    // Words may follow what stands in front closely, so an `end` stops the field below it.
    const end = Number(canvas.dataset.end);
    if (end) gl!.uniform2f(at!.fade, y + h + end, end);
    else gl!.uniform2f(at!.fade, height, Math.min(260, height * .3));
  }

  function draw() {
    gl!.uniform1f(at!.time, time);
    gl!.uniform1f(at!.reveal, reveal);
    gl!.uniform1f(at!.turns, sweep.turns);
    gl!.uniform4f(at!.logo, logo.x, logo.y, logo.size, sweep.turns);
    gl!.uniform3f(at!.sweep, sweep.x, sweep.y, sweep.reach);
    gl!.uniform3f(at!.pointer, pointer.x, pointer.y, pointer.strength);
    gl!.drawArrays(gl!.TRIANGLES, 0, 3);
  }

  function turn() {
    if (!sweep.reach) sweep.reach = 1;
  }

  /** Spread the turn under way, or count down to the next. */
  function advance(step: number) {
    if (!sweep.reach) {
      sweep.wait -= step;
      if (sweep.wait <= 0) turn();
      return;
    }
    sweep.reach += spread * step;
    if (sweep.reach < Math.hypot(width, height) + 240) return;
    sweep.reach = 0;
    sweep.turns = (sweep.turns + 1) % 4;
    sweep.wait = rest;
  }

  /** Whether to keep animating after this frame. */
  function keepsUp(step: number) {
    spent += step;
    if (++frames < sample) return true;
    const slow = spent / frames > slowFrame;
    frames = spent = 0;
    if (!slow) return true;
    if (quality < .5) return false;
    quality *= .6;
    measure();
    return true;
  }

  function tick(now: number) {
    const elapsed = (now - last) / 1000;
    const step = Math.min(elapsed, .05);
    last = now;
    if (!keepsUp(elapsed)) {
      stopped = true;
      update();
      return;
    }
    time += step;
    reveal = Math.min(1, reveal + step / 1.9);
    advance(step);
    const ease = 1 - Math.exp(-step * 7);
    pointer.x += (pointer.targetX - pointer.x) * ease;
    pointer.y += (pointer.targetY - pointer.y) * ease;
    pointer.strength += (pointer.target - pointer.strength) * ease * .6;
    draw();
    frame = requestAnimationFrame(tick);
  }

  function update() {
    cancelAnimationFrame(frame);
    if (!at || !width) return;
    if (still.matches || stopped) {
      reveal = 1;
      sweep.reach = 0;
      draw();
    } else if (visible) {
      last = performance.now();
      frames = spent = 0;
      frame = requestAnimationFrame(tick);
    } else {
      draw();
    }
  }

  new ResizeObserver(() => { if (at) { measure(); update(); } }).observe(scene);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    update();
  }).observe(canvas);
  new MutationObserver(() => { if (at) { colours(); update(); } })
    .observe(document.documentElement, { attributeFilter: ['data-theme'] });
  still.addEventListener('change', update);
  // The web font changes the size of the words the field keeps clear of.
  document.fonts.ready.then(() => { if (at) { measure(); update(); } });

  if (matchMedia('(hover: hover)').matches) {
    scene.addEventListener('pointermove', event => {
      const area = canvas.getBoundingClientRect();
      pointer.targetX = event.clientX - area.x;
      pointer.targetY = event.clientY - area.y;
      if (pointer.strength < .02) {
        pointer.x = pointer.targetX;
        pointer.y = pointer.targetY;
      }
      pointer.target = 1;
    }, { passive: true });
    scene.addEventListener('pointerleave', () => { pointer.target = 0; });
  }
  scene.addEventListener('field:turn', turn);

  canvas.addEventListener('webglcontextlost', event => {
    event.preventDefault();
    cancelAnimationFrame(frame);
    at = null;
  });
  canvas.addEventListener('webglcontextrestored', () => {
    at = compile(gl);
    if (at) { colours(); measure(); update(); }
  });

  colours();
  measure();
  update();
}
