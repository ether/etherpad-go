// The version history of a presentation: the versions on the right, the
// chosen one as a list of its slides on the left. Restoring makes ordinary
// changes on the server, so nothing gets lost and everyone sees it.
import { fetchHistory, groupRevisions, restoreVersion, type HistoryResponse, type Version } from '../sheet/sheetHistory';
import { Deck, type DeckData } from './model';
import { renderSlide } from './render';
import { t } from './strings';

const when = (ts: number): string => new Date(ts).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });

async function fetchDeck(rev: number): Promise<Deck> {
  const res = await fetch(`${location.pathname}/history/${rev}`, { credentials: 'same-origin', cache: 'no-store' });
  if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
  return Deck.fromData(((await res.json()) as { deck: DeckData }).deck);
}

export interface History {
  changed(): void; // the presentation has a new version
}

export function openHistory(parent: HTMLElement, readOnly: boolean, onRestored: (version: string) => void, onClose: () => void): History {
  const node = (tag: string, cls: string, text = ''): HTMLElement => {
    const e = document.createElement(tag);
    e.className = cls;
    e.textContent = text;
    return e;
  };
  const button = (cls: string, text: string, run: () => void): HTMLButtonElement => {
    const b = node('button', cls, text) as HTMLButtonElement;
    b.type = 'button';
    b.addEventListener('click', run);
    return b;
  };

  const panel = node('div', 'sl-history');
  panel.setAttribute('role', 'dialog');
  panel.setAttribute('aria-modal', 'true');
  panel.setAttribute('aria-label', t('slides.history.title', 'Version history'));
  panel.tabIndex = -1;
  const head = node('div', 'sl-history-head');
  const restore = button('sl-btn sl-history-restore', t('slides.history.restore', 'Restore this version'), () => {
    if (sure) void doRestore();
    else ask(true);
  });
  // It changes the presentation for everyone, so one click is not enough.
  let sure = false;
  const ask = (now: boolean): void => {
    sure = now;
    restore.textContent = now ? t('slides.history.sure', 'Restore it for everyone?') : t('slides.history.restore', 'Restore this version');
  };
  restore.addEventListener('blur', () => ask(false));
  restore.hidden = true;
  head.append(
    node('strong', 'sl-history-title', t('slides.history.title', 'Version history')),
    restore,
    button('sl-btn', t('slides.history.close', 'Close'), () => close()),
  );
  const main = node('div', 'sl-history-main');
  const preview = node('div', 'sl-history-slides');
  const list = node('div', 'sl-history-list');
  main.append(preview, list);
  panel.append(head, main);
  // Neither the keys nor Tab may reach the editor below.
  const below = ([...parent.children] as HTMLElement[]).filter((e) => !e.inert);
  for (const e of below) e.inert = true;
  parent.appendChild(panel);

  const before = document.activeElement as HTMLElement | null;
  const off = new AbortController();
  function close(): void {
    off.abort();
    clearTimeout(timer);
    panel.remove();
    for (const e of below) e.inert = false;
    onClose();
    before?.focus?.();
  }
  // The editor below must not get the keys.
  document.addEventListener('keydown', (ev) => {
    ev.stopPropagation();
    if (ev.key === 'Escape') close();
  }, { capture: true, signal: off.signal });
  panel.focus();

  let chosen: { rev: number; label: string; current: boolean } | null = null;
  let loads = 0;
  let deck: Deck | null = null;
  const draw = (): void => {
    if (!deck) return;
    const width = Math.min(960, preview.clientWidth - 48);
    if (width <= 0) return;
    const k = width / deck.width;
    preview.replaceChildren(...deck.slides.map((s) => {
      const frame = node('div', `sl-history-slide${s.hidden ? ' sl-hidden' : ''}`);
      frame.style.width = `${width}px`;
      frame.style.height = `${deck!.height * k}px`;
      const view = renderSlide(deck!, s);
      view.style.transform = `scale(${k})`;
      frame.appendChild(view);
      return frame;
    }));
  };
  window.addEventListener('resize', draw, { signal: off.signal });

  const mark = (): void => {
    for (const b of list.children) b.setAttribute('aria-current', String((b as HTMLElement).dataset.rev === String(chosen?.rev)));
  };
  const show = (v: Version, label: string, current: boolean): void => {
    const load = ++loads;
    chosen = { rev: v.rev, label, current };
    ask(false);
    restore.hidden = true;
    mark();
    preview.replaceChildren(node('p', 'sl-history-note', t('slides.history.loading', 'Loading…')));
    fetchDeck(v.rev).then((d) => {
      if (load !== loads) return;
      deck = d;
      draw();
      preview.scrollTop = 0;
      restore.hidden = readOnly || current;
    }, (err: Error) => {
      if (load !== loads) return;
      deck = null;
      preview.replaceChildren(node('p', 'sl-history-note', t('slides.history.failed', 'This version could not be loaded: {{error}}', { error: err.message })));
    });
  };

  async function doRestore(): Promise<void> {
    if (!chosen) return;
    const { rev, label } = chosen;
    restore.disabled = true;
    try {
      await restoreVersion(rev);
      close();
      onRestored(label);
    } catch (err) {
      restore.disabled = false;
      deck = null;
      preview.replaceChildren(node('p', 'sl-history-note', t('slides.history.restoreFailed', 'Restoring failed: {{error}}', { error: (err as Error).message })));
    }
  }

  const labelOf = (v: Version): string => (v.rev === 0 ? t('slides.history.original', 'Original version') : when(v.end));
  const fill = (h: HistoryResponse): void => {
    const versions: Version[] = [...groupRevisions(h.revisions), { rev: 0, from: 0, start: 0, end: 0, authors: [] }];
    list.replaceChildren(...versions.map((v, i) => {
      const label = labelOf(v);
      const b = button('sl-history-version', '', () => show(v, label, i === 0));
      b.dataset.rev = String(v.rev);
      b.appendChild(node('span', 'sl-history-when', label));
      if (i === 0) b.appendChild(node('span', 'sl-history-now', t('slides.history.current', 'Current version')));
      const who = node('span', 'sl-history-who', v.authors.map((id) => h.authors[id]?.name || t('slides.anonymous', 'Anonymous')).join(', '));
      if (v.authors.length > 0) b.appendChild(who);
      return b;
    }));
    // Who looks at the current version goes on doing so; an older one stays.
    if (chosen && !chosen.current) mark();
    else show(versions[0], labelOf(versions[0]), true);
  };
  let timer: ReturnType<typeof setTimeout> | undefined;
  let asked = 0;
  const load = (): void => {
    timer = undefined;
    const mine = ++asked;
    fetchHistory().then((h) => {
      if (!off.signal.aborted && mine === asked) fill(h);
    }, (err: Error) => {
      if (mine === asked) list.replaceChildren(node('p', 'sl-history-note', t('slides.history.unavailable', 'The history could not be loaded: {{error}}', { error: err.message })));
    });
  };
  list.appendChild(node('p', 'sl-history-note', t('slides.history.loading', 'Loading…')));
  load();
  // Someone typing makes many versions; once in a while is enough.
  return { changed: () => { timer ??= setTimeout(load, 1000); } };
}
