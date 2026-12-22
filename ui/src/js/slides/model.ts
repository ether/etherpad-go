// The presentation model on the client, mirroring lib/slides: a deck of
// slides holding positioned elements. Structural changes are ops the server
// orders; the texts of boxes and the speaker notes are attributed texts
// changed by Etherpad changesets.
//
// Text attributes are numbered in this client's own pool. Ops from the
// server carry the deck's numbering in `pool` and are moved into the local
// numbering on arrival (internOp); ops this client sends carry its local
// numbering in `pool`, which the server moves into the deck's (Intern in
// lib/slides/pool.go).
import AttributePool from '../AttributePool';
import { applyToAText, makeAText } from '../Changeset';
import type { AText } from '../types/AText';
import { convertText } from '../codePoints';

export type ElementType = 'text' | 'shape' | 'image' | 'line';

export interface Theme {
  background?: string;
  textColor?: string;
  accent?: string;
  font?: string;
}

export interface SlideElement {
  id: string;
  type: ElementType;
  x: number;
  y: number;
  w: number;
  h: number;
  rot?: number;
  shape?: string;
  fill?: string;
  stroke?: string;
  strokeWidth?: number;
  text?: AText;
  fontSize?: number;
  color?: string;
  font?: string;
  align?: string;
  valign?: string;
  role?: string;
  asset?: string;
  alt?: string;
}

export interface Slide {
  id: string;
  layout?: string;
  background?: string;
  hidden?: boolean;
  notes: AText;
  elements: SlideElement[];
}

export interface DeckData {
  title?: string;
  width: number;
  height: number;
  theme: Theme;
  slides: Slide[];
  pool?: { numToAttrib: Record<string, [string, string]>; nextNum: number };
}

export type ElementPatch = Partial<Omit<SlideElement, 'id' | 'type' | 'text' | 'role'>>;

export interface Op {
  type:
    | 'setDeck'
    | 'addSlide'
    | 'deleteSlide'
    | 'moveSlide'
    | 'setSlide'
    | 'addElement'
    | 'deleteElement'
    | 'moveElement'
    | 'setElement'
    | 'text';
  baseRev?: number;
  cid?: string;
  slide?: string;
  element?: string;
  index?: number;
  slideData?: Slide;
  elementData?: SlideElement;
  deck?: { title?: string; width?: number; height?: number; theme?: Theme };
  slideProps?: { layout?: string; background?: string; hidden?: boolean };
  props?: ElementPatch;
  changeset?: string;
  pool?: Record<string, [string, string]>;
  noop?: boolean;
}

// The shapes lib/slides knows, and the slide limits.
export const SHAPES = ['rect', 'roundRect', 'ellipse', 'triangle', 'diamond', 'rightArrow', 'leftArrow', 'star5', 'callout'];
export const LAYOUTS = ['blank', 'title', 'title-content', 'section'];
export const MAX_SLIDES = 500;
export const MAX_ELEMENTS = 500;

export const emptyText = (): AText => makeAText('\n');

const cloneText = (t: AText): AText => ({ text: t.text, attribs: t.attribs });

export const cloneElement = (e: SlideElement): SlideElement => ({ ...e, text: e.text ? cloneText(e.text) : undefined });

export const cloneSlide = (s: Slide): Slide => ({ ...s, notes: cloneText(s.notes), elements: s.elements.map(cloneElement) });

// newSlide is a slide of a layout with its placeholders (NewSlide in Go).
export function newSlide(id: string, layout: string, width: number, height: number): Slide {
  const s: Slide = { id, layout, notes: emptyText(), elements: [] };
  const w = width;
  const h = height;
  const box = (name: string, x: number, y: number, bw: number, bh: number, size: number, align: string): SlideElement => ({
    id: name, type: 'text', x, y, w: bw, h: bh, text: emptyText(), fontSize: size, align, valign: 'middle', role: name,
  });
  switch (layout) {
    case 'title':
      s.elements.push(box('title', w * 0.1, h * 0.3, w * 0.8, h * 0.2, 80, 'center'));
      s.elements.push(box('subtitle', w * 0.1, h * 0.52, w * 0.8, h * 0.12, 40, 'center'));
      break;
    case 'title-content': {
      s.elements.push(box('title', w * 0.06, h * 0.06, w * 0.88, h * 0.14, 60, 'left'));
      const body = box('body', w * 0.06, h * 0.24, w * 0.88, h * 0.66, 36, 'left');
      body.valign = 'top';
      s.elements.push(body);
      break;
    }
    case 'section':
      s.elements.push(box('title', w * 0.1, h * 0.4, w * 0.8, h * 0.2, 72, 'left'));
      break;
  }
  return s;
}

const clampIndex = (i: number | undefined, len: number): number => Math.max(0, Math.min(i ?? 0, len));

export class Deck {
  title = '';
  width = 1920;
  height = 1080;
  theme: Theme = {};
  slides: Slide[] = [];
  pool = new AttributePool();

  static fromData(d: DeckData): Deck {
    const deck = new Deck();
    deck.title = d.title ?? '';
    deck.width = d.width || 1920;
    deck.height = d.height || 1080;
    deck.theme = { ...(d.theme ?? {}) };
    deck.slides = (d.slides ?? []).map((s) => cloneSlide({ ...s, elements: s.elements ?? [] }));
    if (d.pool) {
      deck.pool.fromJsonable({ numToAttrib: d.pool.numToAttrib, nextNum: d.pool.nextNum } as never);
    }
    // The server counts text in code points, the changeset code in UTF-16.
    for (const s of deck.slides) {
      s.notes = convertText(s.notes, 'units');
      for (const e of s.elements) if (e.text) e.text = convertText(e.text, 'units');
    }
    return deck;
  }

  clone(): Deck {
    const c = new Deck();
    c.title = this.title;
    c.width = this.width;
    c.height = this.height;
    c.theme = { ...this.theme };
    c.slides = this.slides.map(cloneSlide);
    c.pool = this.pool.clone();
    return c;
  }

  slideById(id: string | undefined): Slide | undefined {
    return this.slides.find((s) => s.id === id);
  }

  slideIndex(id: string | undefined): number {
    return this.slides.findIndex((s) => s.id === id);
  }

  element(slide: string | undefined, element: string | undefined): SlideElement | undefined {
    return this.slideById(slide)?.elements.find((e) => e.id === element);
  }

  // textOf is the text an op of type text targets: an element's, or the
  // slide's notes when element is empty.
  textOf(slide: string | undefined, element: string | undefined): AText | undefined {
    const s = this.slideById(slide);
    if (!s) return undefined;
    if (!element) return s.notes;
    return s.elements.find((e) => e.id === element)?.text;
  }

  // apply changes the deck by an op in this client's numbering. Like the
  // server, an op whose target is gone does nothing.
  apply(op: Op): void {
    if (op.noop) return;
    switch (op.type) {
      case 'setDeck': {
        const p = op.deck ?? {};
        if (p.title !== undefined) this.title = p.title;
        if (p.width !== undefined) this.width = p.width;
        if (p.height !== undefined) this.height = p.height;
        if (p.theme) {
          for (const k of ['background', 'textColor', 'accent', 'font'] as const) {
            if (p.theme[k] !== undefined) this.theme[k] = p.theme[k];
          }
        }
        return;
      }
      case 'addSlide':
        if (!op.slideData || this.slideById(op.slide) || this.slides.length >= MAX_SLIDES) return;
        this.slides.splice(clampIndex(op.index, this.slides.length), 0, cloneSlide(op.slideData));
        return;
      case 'deleteSlide': {
        const i = this.slideIndex(op.slide);
        if (i >= 0 && this.slides.length > 1) this.slides.splice(i, 1);
        return;
      }
      case 'moveSlide': {
        const i = this.slideIndex(op.slide);
        if (i < 0) return;
        const [s] = this.slides.splice(i, 1);
        this.slides.splice(clampIndex(op.index, this.slides.length), 0, s);
        return;
      }
      case 'setSlide': {
        const s = this.slideById(op.slide);
        const p = op.slideProps;
        if (!s || !p) return;
        if (p.layout !== undefined) s.layout = p.layout;
        if (p.background !== undefined) s.background = p.background;
        if (p.hidden !== undefined) s.hidden = p.hidden;
        return;
      }
    }
    const s = this.slideById(op.slide);
    if (!s) return;
    switch (op.type) {
      case 'addElement':
        if (!op.elementData || s.elements.some((e) => e.id === op.element) || s.elements.length >= MAX_ELEMENTS) return;
        s.elements.splice(clampIndex(op.index, s.elements.length), 0, cloneElement(op.elementData));
        return;
      case 'deleteElement': {
        const i = s.elements.findIndex((e) => e.id === op.element);
        if (i >= 0) s.elements.splice(i, 1);
        return;
      }
      case 'moveElement': {
        const i = s.elements.findIndex((e) => e.id === op.element);
        if (i < 0) return;
        const [e] = s.elements.splice(i, 1);
        s.elements.splice(clampIndex(op.index, s.elements.length), 0, e);
        return;
      }
      case 'setElement': {
        const i = s.elements.findIndex((e) => e.id === op.element);
        if (i < 0 || !op.props) return;
        const next = { ...s.elements[i] } as unknown as Record<string, unknown>;
        for (const [k, v] of Object.entries(op.props)) if (v !== undefined) next[k] = v;
        s.elements[i] = next as unknown as SlideElement;
        return;
      }
      case 'text': {
        const t = this.textOf(op.slide, op.element);
        if (!t || !op.changeset) return;
        const next = applyToAText(op.changeset, t, this.pool);
        t.text = next.text;
        t.attribs = next.attribs;
        return;
      }
    }
  }
}

// --- attribute numbering -------------------------------------------------------

// remapAttribs rewrites the attribute numbers (*n) of an attribution or a
// changeset; the char bank after '$' stays as it is.
export function remapAttribs(s: string, map: (n: number) => number): string {
  let out = '';
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '$') return out + s.slice(i);
    if (c !== '*') {
      out += c;
      continue;
    }
    let j = i + 1;
    while (j < s.length && /[0-9a-z]/.test(s[j])) j++;
    out += `*${map(parseInt(s.slice(i + 1, j), 36)).toString(36)}`;
    i = j - 1;
  }
  return out;
}

// eachText calls f with every attributed text an op carries, and lets f
// replace its attribution (or the changeset).
function mapTexts(op: Op, f: (attribs: string) => string): Op {
  const out: Op = { ...op };
  if (op.changeset) out.changeset = f(op.changeset);
  if (op.slideData) {
    out.slideData = cloneSlide(op.slideData);
    out.slideData.notes.attribs = f(out.slideData.notes.attribs);
    for (const e of out.slideData.elements) if (e.text) e.text.attribs = f(e.text.attribs);
  }
  if (op.elementData?.text) {
    out.elementData = cloneElement(op.elementData);
    out.elementData.text!.attribs = f(out.elementData.text!.attribs);
  }
  return out;
}

// internOp moves an op from the server's numbering (its pool) into the local
// pool.
export function internOp(op: Op, pool: AttributePool): Op {
  const wire = op.pool ?? {};
  const remap = (n: number): number => {
    const pair = wire[String(n)];
    if (!pair) throw new Error(`attribute ${n} not in the op's pool`);
    return pool.putAttrib([pair[0], pair[1]]);
  };
  const out = mapTexts(op, (s) => remapAttribs(s, remap));
  delete out.pool;
  return out;
}

// withPool sets the op's pool to the local attributes its texts use, which
// is how the server reads them.
export function withPool(op: Op, pool: AttributePool): Op {
  const used: Record<string, [string, string]> = {};
  mapTexts(op, (s) =>
    remapAttribs(s, (n) => {
      const a = pool.getAttrib(n);
      if (a) used[String(n)] = [a[0], a[1]];
      return n;
    }),
  );
  const out = { ...op };
  if (Object.keys(used).length > 0) out.pool = used;
  else delete out.pool;
  return out;
}
