// Presenting: the slides one by one over the whole screen, drawn from the
// live deck, so a typo someone fixes meanwhile is fixed on the wall too. The
// presenter view is a second window with the notes, the next slide and the
// time; this window draws and controls both.
import type { Deck, Slide } from './model';
import { renderSlide } from './render';
import { SLIDES_CSS } from './slidesTheme';
import { plainText } from './text';
import { t } from './strings';

export interface ShowOptions {
  deck(): Deck;
  start: string; // slide id
  speaker: boolean; // open the presenter view
  onEnd(slide: string): void;
  onBlocked(): void; // the browser did not let the presenter view open
}

export interface Show {
  update(): void; // the deck changed
  close(): void;
}

// shownSlides are the slides a presentation goes through: all but the hidden
// ones - and the current one, when somebody starts from a hidden slide.
export const shownSlides = (deck: Deck, current: string): Slide[] => deck.slides.filter((s) => !s.hidden || s.id === current);

export const clock = (ms: number): string => {
  const s = Math.floor(ms / 1000);
  const two = (n: number): string => String(n).padStart(2, '0');
  const h = Math.floor(s / 3600);
  return `${h > 0 ? `${h}:` : ''}${two(Math.floor(s / 60) % 60)}:${two(s % 60)}`;
};

const SWIPE = 40; // px

export function startShow(opts: ShowOptions): Show {
  let current = opts.start;
  let index = Math.max(0, shownSlides(opts.deck(), current).findIndex((s) => s.id === current));
  let ended = false; // past the last slide
  let black = false;
  let speaker: Window | null = null;
  let closed = false;
  const started = Date.now();
  const off = new AbortController();

  const overlay = document.createElement('div');
  overlay.className = 'sl-show';
  overlay.tabIndex = -1;
  overlay.setAttribute('role', 'dialog');
  overlay.setAttribute('aria-label', t('slides.presentation', 'Presentation'));
  const stage = document.createElement('div');
  stage.className = 'sl-show-stage';
  const count = document.createElement('span');
  count.className = 'sl-show-count';
  const bar = document.createElement('div');
  bar.className = 'sl-show-bar';
  overlay.append(stage, bar);
  const barButton = (label: string, title: string, run: () => void): void => {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = label;
    b.title = title;
    b.setAttribute('aria-label', title);
    b.addEventListener('click', (ev) => {
      ev.stopPropagation();
      run();
    });
    bar.appendChild(b);
  };
  barButton('‹', t('slides.previous', 'Previous slide'), () => go(-1));
  bar.appendChild(count);
  barButton('›', t('slides.next', 'Next slide'), () => go(1));
  barButton(t('slides.notes.short', 'Notes'), t('slides.presenter.key', 'Presenter view (P)'), () => openSpeaker());
  if (document.fullscreenEnabled) barButton('⛶', t('slides.fullscreen', 'Full screen (F)'), () => toggleFullscreen());
  barButton('✕', t('slides.end', 'End the presentation (Esc)'), () => close());

  // --- drawing -------------------------------------------------------------------

  // draw puts a slide into a box, as large as fits.
  const draw = (box: HTMLElement, slide: Slide | undefined, message: string): void => {
    const deck = opts.deck();
    box.textContent = '';
    if (!slide) {
      const p = document.createElement('p');
      p.className = 'sl-show-end';
      p.textContent = message;
      box.appendChild(p);
      return;
    }
    const scale = Math.min(box.clientWidth / deck.width, box.clientHeight / deck.height);
    const view = renderSlide(deck, slide);
    view.style.transform = `translate(${(box.clientWidth - deck.width * scale) / 2}px, ${(box.clientHeight - deck.height * scale) / 2}px) scale(${scale})`;
    box.appendChild(view);
  };

  const render = (): void => {
    if (closed) return;
    const slides = shownSlides(opts.deck(), current);
    // The slide on screen may have been moved, hidden or deleted.
    const at = slides.findIndex((s) => s.id === current);
    if (at >= 0) index = at;
    else {
      index = Math.max(0, Math.min(index, slides.length - 1));
      current = slides[index]?.id ?? '';
    }
    const now = ended ? undefined : slides[index];
    overlay.classList.toggle('sl-show-black', black);
    draw(stage, now, t('slides.ended', 'End of the presentation'));
    count.textContent = `${ended ? slides.length : index + 1} / ${slides.length}`;
    drawSpeaker(slides, now);
  };

  // go moves on by one step, or to the first or last slide.
  const go = (step: 1 | -1 | 'first' | 'last'): void => {
    const slides = shownSlides(opts.deck(), current);
    black = false;
    if (step === 'first' || step === 'last') {
      ended = false;
      index = step === 'first' ? 0 : slides.length - 1;
    } else if (ended) {
      if (step === 1) {
        close();
        return;
      }
      ended = false;
    } else if (step === 1 && index >= slides.length - 1) ended = true;
    else index = Math.max(0, index + step);
    current = slides[index]?.id ?? current;
    render();
  };

  // --- presenter view --------------------------------------------------------------

  const openSpeaker = (): void => {
    if (speaker && !speaker.closed) {
      speaker.focus();
      return;
    }
    speaker = window.open('', '', 'popup,width=1000,height=700');
    if (!speaker) {
      opts.onBlocked();
      return;
    }
    const doc = speaker.document;
    doc.title = t('slides.presenter', 'Presenter view');
    const style = doc.createElement('style');
    style.textContent = SLIDES_CSS;
    doc.head.appendChild(style);
    doc.body.className = 'sl-speaker';
    doc.body.innerHTML = `
      <div class="sl-speaker-now"></div>
      <div class="sl-speaker-side">
        <div class="sl-speaker-next"></div>
        <div class="sl-speaker-notes" tabindex="0"></div>
      </div>
      <div class="sl-speaker-bar">
        <button type="button" data-step="-1"></button>
        <button type="button" data-step="1"></button>
        <span class="sl-speaker-count"></span>
        <span class="sl-speaker-time"></span>
      </div>`;
    const say = (selector: string, label: string, text?: string): void => {
      const node = doc.querySelector<HTMLElement>(selector)!;
      node.setAttribute('aria-label', label);
      if (text) node.textContent = text;
    };
    say('.sl-speaker-notes', t('slides.notes', 'Speaker notes'));
    say('[data-step="-1"]', t('slides.previous', 'Previous slide'), `‹ ${t('slides.previous.short', 'Back')}`);
    say('[data-step="1"]', t('slides.next', 'Next slide'), `${t('slides.next.short', 'Next')} ›`);
    doc.querySelectorAll<HTMLButtonElement>('[data-step]').forEach((b) =>
      b.addEventListener('click', () => go(b.dataset.step === '1' ? 1 : -1)),
    );
    doc.addEventListener('keydown', onKey);
    speaker.addEventListener('resize', render);
    // Fonts and sizes are there after the first layout of the new window.
    speaker.requestAnimationFrame(render);
    render();
    tick();
  };

  const drawSpeaker = (slides: Slide[], now: Slide | undefined): void => {
    if (!speaker || speaker.closed) return;
    const q = (cls: string): HTMLElement => speaker!.document.querySelector<HTMLElement>(`.${cls}`)!;
    draw(q('sl-speaker-now'), now, t('slides.ended', 'End of the presentation'));
    draw(q('sl-speaker-next'), now && slides[index + 1], now ? t('slides.last', 'Last slide') : '');
    q('sl-speaker-notes').textContent = now ? plainText(now.notes, opts.deck().pool) || t('slides.noNotes', 'No notes for this slide.') : '';
    q('sl-speaker-count').textContent = count.textContent;
  };

  const tick = (): void => {
    if (!speaker || speaker.closed) return;
    const el = speaker.document.querySelector('.sl-speaker-time');
    if (el) el.textContent = clock(Date.now() - started);
  };
  const timer = setInterval(tick, 1000);

  // --- control -----------------------------------------------------------------------

  const toggleFullscreen = (): void => {
    if (document.fullscreenElement) void document.exitFullscreen().catch(() => {});
    else void overlay.requestFullscreen?.().catch(() => {}); // stays a page-filling view
  };

  function onKey(ev: KeyboardEvent): void {
    ev.stopPropagation(); // not the editor's
    if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
    const onButton = (ev.target as HTMLElement | null)?.closest?.('button') && (ev.key === ' ' || ev.key === 'Enter');
    if (onButton) return;
    const actions: Record<string, () => void> = {
      ArrowRight: () => go(1), ArrowDown: () => go(1), PageDown: () => go(1), ' ': () => go(1), Enter: () => go(1), n: () => go(1),
      ArrowLeft: () => go(-1), ArrowUp: () => go(-1), PageUp: () => go(-1), Backspace: () => go(-1),
      Home: () => go('first'), End: () => go('last'),
      Escape: () => close(), p: openSpeaker, f: toggleFullscreen,
      b: () => {
        black = !black;
        render();
      },
    };
    const run = actions[ev.key.length === 1 ? ev.key.toLowerCase() : ev.key];
    if (!run) return;
    ev.preventDefault();
    run();
  }

  let down: { x: number; y: number } | null = null;
  overlay.addEventListener('pointerdown', (ev) => (down = { x: ev.clientX, y: ev.clientY }));
  stage.addEventListener('click', (ev) => {
    const dx = down ? ev.clientX - down.x : 0;
    if (Math.abs(dx) > SWIPE) go(dx < 0 ? 1 : -1);
    // The left edge goes back, for touch screens without keys.
    else go(ev.clientX < window.innerWidth * 0.15 ? -1 : 1);
  });

  // The pointer and the buttons hide while nothing moves.
  let idle: ReturnType<typeof setTimeout> | undefined;
  const wake = (): void => {
    overlay.classList.remove('sl-show-idle');
    clearTimeout(idle);
    idle = setTimeout(() => overlay.classList.add('sl-show-idle'), 2500);
  };
  overlay.addEventListener('pointermove', wake);

  // Leaving full screen (Esc does, without a key event) ends the show.
  let wasFull = false;
  document.addEventListener(
    'fullscreenchange',
    () => {
      const full = document.fullscreenElement === overlay;
      if (wasFull && !full && !(speaker && !speaker.closed)) close();
      wasFull = full;
    },
    { signal: off.signal },
  );
  window.addEventListener('keydown', onKey, { signal: off.signal, capture: true });
  window.addEventListener('pagehide', () => speaker?.close(), { signal: off.signal });
  const sizes = new ResizeObserver(render);

  // Keep the screen on where the browser can.
  let lock: { release(): Promise<void> } | null = null;
  void (navigator as { wakeLock?: { request(type: string): Promise<{ release(): Promise<void> }> } }).wakeLock
    ?.request('screen')
    .then((l) => {
      if (closed) void l.release();
      else lock = l;
    })
    .catch(() => {});

  function close(): void {
    if (closed) return;
    closed = true;
    off.abort();
    sizes.disconnect();
    clearInterval(timer);
    clearTimeout(idle);
    speaker?.close();
    void lock?.release().catch(() => {});
    if (document.fullscreenElement === overlay) void document.exitFullscreen().catch(() => {});
    overlay.remove();
    opts.onEnd(current);
  }

  document.body.appendChild(overlay);
  overlay.focus();
  sizes.observe(overlay);
  if (opts.speaker) openSpeaker();
  else toggleFullscreen();
  render();
  wake();
  return { update: render, close };
}
