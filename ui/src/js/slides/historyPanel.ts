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

export function openHistory(parent: HTMLElement, readOnly: boolean, onRestored: (version: string) => void): void {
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
  const restore = button('sl-btn sl-history-restore', t('slides.history.restore', 'Restore this version'), () => void doRestore());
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
  parent.appendChild(panel);

  const before = document.activeElement as HTMLElement | null;
  const off = new AbortController();
  function close(): void {
    off.abort();
    panel.remove();
    before?.focus?.();
  }
  // The editor below must not get the keys.
  document.addEventListener('keydown', (ev) => {
    ev.stopPropagation();
    if (ev.key === 'Escape') close();
  }, { capture: true, signal: off.signal });
  panel.focus();

  let chosen: { rev: number; label: string } | null = null;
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

  const show = (v: Version, label: string, current: boolean): void => {
    const load = ++loads;
    chosen = { rev: v.rev, label };
    restore.hidden = true;
    for (const b of list.children) b.setAttribute('aria-current', String((b as HTMLElement).dataset.rev === String(v.rev)));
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

  const fill = (h: HistoryResponse): void => {
    const versions: Version[] = [...groupRevisions(h.revisions), { rev: 0, from: 0, start: 0, end: 0, authors: [] }];
    list.replaceChildren(...versions.map((v, i) => {
      const label = v.rev === 0 ? t('slides.history.original', 'Original version') : when(v.end);
      const b = button('sl-history-version', '', () => show(v, label, i === 0));
      b.dataset.rev = String(v.rev);
      b.appendChild(node('span', 'sl-history-when', label));
      if (i === 0) b.appendChild(node('span', 'sl-history-now', t('slides.history.current', 'Current version')));
      const who = node('span', 'sl-history-who', v.authors.map((id) => h.authors[id]?.name || t('slides.anonymous', 'Anonymous')).join(', '));
      if (v.authors.length > 0) b.appendChild(who);
      return b;
    }));
    (list.firstElementChild as HTMLElement).click();
  };
  list.appendChild(node('p', 'sl-history-note', t('slides.history.loading', 'Loading…')));
  fetchHistory().then((h) => {
    if (!off.signal.aborted) fill(h);
  }, (err: Error) => {
    list.replaceChildren(node('p', 'sl-history-note', t('slides.history.unavailable', 'The history could not be loaded: {{error}}', { error: err.message })));
  });
}
