// invertOp is the op that undoes op on the deck as it is before op; null when
// op changes nothing there.
import type { Deck, ElementPatch, Op, SlideElement, Slide } from './model';
import { cloneElement, cloneSlide } from './model';
import { inverseChangeset, withoutForeignAuthors } from './text';

const NUMERIC = new Set(['x', 'y', 'w', 'h', 'rot', 'strokeWidth', 'fontSize']);

export function invertOp(deck: Deck, op: Op, me: string): Op | null {
  const ownElement = (e: SlideElement): SlideElement => {
    const c = cloneElement(e);
    if (c.text) c.text = withoutForeignAuthors(c.text, deck.pool, me);
    return c;
  };
  const ownSlide = (s: Slide): Slide => {
    const c = cloneSlide(s);
    c.notes = withoutForeignAuthors(c.notes, deck.pool, me);
    c.elements = c.elements.map(ownElement);
    return c;
  };
  if (op.type === 'setDeck') {
    const p = op.deck ?? {};
    const back: NonNullable<Op['deck']> = {};
    if (p.title !== undefined) back.title = deck.title;
    if (p.width !== undefined) back.width = deck.width;
    if (p.height !== undefined) back.height = deck.height;
    if (p.theme) {
      back.theme = {};
      for (const k of Object.keys(p.theme) as Array<keyof typeof p.theme>) back.theme[k] = deck.theme[k] ?? '';
    }
    return { type: 'setDeck', deck: back };
  }
  const s = deck.slideById(op.slide);
  if (op.type === 'addSlide') return s ? null : { type: 'deleteSlide', slide: op.slide };
  if (!s) return null;
  const at = deck.slideIndex(op.slide);
  if (op.type === 'deleteSlide') {
    return deck.slides.length > 1 ? { type: 'addSlide', slide: s.id, index: at, slideData: ownSlide(s) } : null;
  }
  if (op.type === 'moveSlide') return { type: 'moveSlide', slide: s.id, index: at };
  if (op.type === 'setSlide') {
    const p = op.slideProps ?? {};
    const back: NonNullable<Op['slideProps']> = {};
    if (p.layout !== undefined) back.layout = s.layout ?? '';
    if (p.background !== undefined) back.background = s.background ?? '';
    if (p.hidden !== undefined) back.hidden = s.hidden ?? false;
    return { type: 'setSlide', slide: s.id, slideProps: back };
  }
  if (op.type === 'text') {
    const t = deck.textOf(op.slide, op.element);
    if (!t || !op.changeset) return null;
    return { type: 'text', slide: op.slide, element: op.element, changeset: inverseChangeset(op.changeset, t, deck.pool, me) };
  }
  const i = s.elements.findIndex((e) => e.id === op.element);
  if (op.type === 'addElement') return i >= 0 ? null : { type: 'deleteElement', slide: s.id, element: op.element };
  if (i < 0) return null;
  const e = s.elements[i];
  switch (op.type) {
    case 'deleteElement':
      return { type: 'addElement', slide: s.id, element: e.id, index: i, elementData: ownElement(e) };
    case 'moveElement':
      return { type: 'moveElement', slide: s.id, element: e.id, index: i };
    case 'setElement': {
      const now = e as unknown as Record<string, unknown>;
      const back: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(op.props ?? {})) if (v !== undefined) back[k] = now[k] ?? (NUMERIC.has(k) ? 0 : '');
      return { type: 'setElement', slide: s.id, element: e.id, props: back as ElementPatch };
    }
  }
  return null;
}
