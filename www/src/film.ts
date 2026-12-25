import timings from './films.json';

export type FilmName = keyof typeof timings;
type Timing = { duration: number; chapters: Record<string, number> };

/** Part of the 1280 × 800 recording to fill the frame with: left, top, width. */
export type View = [x: number, y: number, width: number];
export interface Shot {
  chapter: string;
  /** Seconds after the chapter starts. Negative values start before it. */
  after?: number;
  wide: View;
  narrow: View;
}

export type ChapterEvent = CustomEvent<{ chapter: string; progress: number }>;

const recording = { width: 1280, height: 800 };
const reduced = matchMedia('(prefers-reduced-motion: reduce)');
const narrow = matchMedia('(max-width: 700px)');

/** Plays a dashboard recording while it is on screen, in the page's theme. */
class DashboardFilm extends HTMLElement {
  #video!: HTMLVideoElement;
  #stage!: HTMLElement;
  #button!: HTMLButtonElement;
  #name!: FilmName;
  #shots: Shot[] = [];
  #chapter = '';
  #visible = false;
  /** The visitor's own choice wins over playing on sight. */
  #wanted = !reduced.matches;

  connectedCallback() {
    this.#video = this.querySelector('video')!;
    this.#stage = this.querySelector('.stage')!;
    this.#button = this.querySelector('button')!;
    this.#name = this.dataset.name as FilmName;
    this.#shots = JSON.parse(this.dataset.shots!);

    this.#button.addEventListener('click', () => {
      this.#wanted = this.#video.paused;
      this.#sync();
    });
    for (const type of ['play', 'pause']) {
      this.#video.addEventListener(type, () => {
        this.toggleAttribute('data-playing', !this.#video.paused);
        this.#button.setAttribute('aria-label', this.#video.paused ? 'Play the recording' : 'Pause the recording');
        if (!this.#video.paused) requestAnimationFrame(this.#follow);
      });
    }
    this.#video.addEventListener('loadeddata', () => this.toggleAttribute('data-ready', true));
    this.#video.addEventListener('seeked', () => this.#update());
    narrow.addEventListener('change', () => this.#update());
    new MutationObserver(() => { if (this.#video.src) this.#load(); })
      .observe(document.documentElement, { attributeFilter: ['data-theme'] });
    new IntersectionObserver(([entry]) => {
      this.#visible = entry.isIntersecting;
      this.#sync();
    }, { threshold: .3 }).observe(this);
    this.#update();
  }

  get #timing(): Timing {
    return timings[this.#name][document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'];
  }

  /** Jump to a chapter and play from there. */
  seek(chapter: string) {
    if (!this.#video.src) this.#load();
    const time = this.#timing.chapters[chapter] + .02;
    if (this.#video.readyState) this.#video.currentTime = time;
    else this.#video.addEventListener('loadedmetadata', () => { this.#video.currentTime = time; }, { once: true });
    if (!reduced.matches) this.#wanted = true;
    this.#sync();
  }

  #load() {
    const theme = document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light';
    const time = this.#video.currentTime;
    this.removeAttribute('data-ready');
    this.#video.src = `/films/${this.#name}-${theme}.mp4`;
    this.#video.currentTime = time;
    this.#sync();
  }

  #sync() {
    if (!this.#wanted || !this.#visible) {
      this.#video.pause();
      return;
    }
    if (!this.#video.src) this.#load();
    // Browsers may refuse to autoplay; the button still works.
    this.#video.play().catch(() => undefined);
  }

  #follow = () => {
    this.#update();
    if (!this.#video.paused) requestAnimationFrame(this.#follow);
  };

  #update() {
    const { duration, chapters } = this.#timing;
    const time = this.#video.currentTime;
    const order = Object.entries(chapters);
    const index = Math.max(0, order.findLastIndex(([, start]) => time >= start));
    const [chapter, start] = order[index];
    const end = order[index + 1]?.[1] ?? duration;
    const progress = Math.min(1, (time - start) / (end - start));
    const detail = { chapter, progress };
    if (chapter !== this.#chapter) {
      this.#chapter = chapter;
      this.dispatchEvent(new CustomEvent('film:chapter', { detail, bubbles: true }));
    }
    this.dispatchEvent(new CustomEvent('film:progress', { detail }));

    const shot = this.#shots.findLast(item => time >= chapters[item.chapter] + (item.after ?? 0)) ?? this.#shots[0];
    if (!shot) return;
    const [x, y, width] = narrow.matches ? shot.narrow : shot.wide;
    const transform = `scale(${recording.width / width}) translate(${-x / recording.width * 100}%, ${-y / recording.height * 100}%)`;
    if (this.#stage.dataset.shot !== transform) {
      this.#stage.dataset.shot = transform;
      this.#stage.style.transform = transform;
    }
  }
}

customElements.define('dashboard-film', DashboardFilm);
export type { DashboardFilm };
