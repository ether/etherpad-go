// SlideTextEditor edits the text of one box in place. The box shows the
// attributed text as lines of formatted runs (renderText); every keystroke is
// turned into a changeset, applied to the deck and drawn again from there, so
// what is on screen is always the deck's text. While an input method is
// composing (and on browsers that do not say what they will change), the
// browser edits the text and the difference is read back afterwards.
import type AttributePool from '../AttributePool';
import type { AText } from '../types/AText';
import {
  FORMATS,
  MAX_LEVEL,
  Shown,
  boxText,
  breakChangeset,
  diffSplice,
  formatChangeset,
  formatsForInsert,
  formatsOfRange,
  listChangeset,
  listOf,
  moveCaret,
  renderText,
  replaceChangeset,
  type Format,
  type ListKind,
} from './text';

export interface TextEditorHost {
  text(): AText | undefined;
  pool(): AttributePool;
  author: string;
  // commit applies a changeset to the deck; the host then calls sync().
  commit(changeset: string): void;
  // The next commit is a step of its own for undo.
  ownStep(): void;
  undo(): void;
  redo(): void;
  done(): void;
  // The caret or its formats changed.
  onSelection(): void;
}

const isBlock = (n: Node): boolean => n instanceof HTMLElement && (n.tagName === 'DIV' || n.tagName === 'P');

// readText reads the text the browser left in an editable.
export function readText(root: Node): string {
  let out = '';
  let open = true; // at the start of a line nothing was written to yet
  const walk = (node: Node): void => {
    for (const c of Array.from(node.childNodes)) {
      if (c.nodeType === Node.TEXT_NODE) {
        out += (c.nodeValue ?? '').replace(/\u00a0/g, ' ');
        if (c.nodeValue) open = false;
      } else if (c instanceof HTMLBRElement) {
        // A line's last <br> only keeps the line open.
        if (c.nextSibling) {
          out += '\n';
          open = true;
        }
      } else if (isBlock(c)) {
        if (c.previousSibling || !open) out += '\n';
        open = true;
        walk(c);
        open = false;
      } else walk(c);
    }
  };
  walk(root);
  return out;
}

// nextList is what a list button makes of a line's list.
export function nextList(list: string, to: ListKind | '' | 'in' | 'out'): string {
  const l = listOf(list);
  if (to === '') return '';
  if (to === 'in') return `${l?.kind ?? 'indent'}${Math.min((l?.level ?? 0) + 1, MAX_LEVEL)}`;
  if (to === 'out') return l && l.level > 1 ? `${l.kind}${l.level - 1}` : '';
  return `${to}${l?.level ?? 1}`;
}

// Places are places in the text (with the markers of lists, see Shown),
// except where the DOM is read or selected.
export class SlideTextEditor {
  private shown = ''; // the text after the last sync
  private map!: Shown; // and how it is on screen
  private drawn = ''; // the same with its attributes; '' when the browser changed it
  private composing = false;
  private next: { start: number; end: number } | null = null;
  // The same as places on screen, for changes that only touch markers.
  private stay: { start: number; end: number } | null = null;
  // Formats switched on or off with only a caret, for what is typed next.
  private typing: { at: number; formats: Set<Format> } | null = null;
  private readonly off = new AbortController();

  constructor(private el: HTMLElement, private host: TextEditorHost) {
    el.contentEditable = 'true';
    el.spellcheck = true;
    el.classList.add('sl-editing');
    const on = <K extends keyof HTMLElementEventMap>(type: K, f: (ev: HTMLElementEventMap[K]) => void): void =>
      el.addEventListener(type, f as EventListener, { signal: this.off.signal });
    on('beforeinput', (ev) => this.beforeInput(ev as InputEvent));
    on('input', () => {
      if (!this.composing) this.readBack();
    });
    on('compositionstart', () => (this.composing = true));
    on('compositionend', () => {
      this.composing = false;
      this.readBack();
    });
    on('keydown', (ev) => this.keydown(ev));
    on('paste', (ev) => {
      ev.preventDefault();
      this.replaceSelection((ev.clipboardData?.getData('text/plain') ?? '').replace(/\r\n?/g, '\n'));
    });
    el.ownerDocument.addEventListener(
      'selectionchange',
      () => {
        if (this.selection()) this.host.onSelection();
      },
      { signal: this.off.signal },
    );
    this.draw();
    el.focus({ preventScroll: true });
    this.select(this.shown.length, this.shown.length);
  }

  destroy(): void {
    if (this.composing) {
      this.composing = false;
      this.readBack();
    }
    this.off.abort();
    this.el.contentEditable = 'false';
    this.el.classList.remove('sl-editing');
  }

  // sync shows the deck's text after it changed, here or elsewhere.
  sync(): void {
    if (this.composing) return; // drawing now would end the composition
    const t = this.host.text();
    // Nothing new, such as a confirmation from the server: leave the
    // selection alone, someone may be extending it.
    if (!this.next && !this.stay && t && this.drawn === t.text + t.attribs) return;
    const now = boxText(t);
    const stay = this.stay;
    const sel = this.next ?? this.directed();
    const moved = this.next !== null;
    this.next = this.stay = null;
    const before = this.shown;
    this.draw();
    if (stay) {
      if (this.el.ownerDocument.activeElement === this.el) this.select(this.map.toText(stay.start), this.map.toText(stay.end));
    } else if (sel && this.el.ownerDocument.activeElement === this.el) {
      if (moved) this.select(sel.start, sel.end);
      else this.select(moveCaret(before, now, sel.start), moveCaret(before, now, sel.end));
    }
  }

  // formats lists the formats at the caret or shared by the selection.
  formats(): Set<Format> {
    const t = this.host.text();
    const sel = this.selection();
    if (!t || !sel) return new Set();
    if (sel.start !== sel.end) return formatsOfRange(t, sel.start, sel.end, this.host.pool());
    if (this.typing?.at === sel.start) return this.typing.formats;
    return formatsForInsert(t, sel.start, this.host.pool());
  }

  toggle(format: Format): void {
    const t = this.host.text();
    const sel = this.selection();
    if (!t || !sel) return;
    const now = this.formats();
    if (sel.start === sel.end) {
      const formats = new Set(FORMATS.filter((f) => (f === format ? !now.has(f) : now.has(f))));
      this.typing = { at: sel.start, formats };
      this.host.onSelection();
      return;
    }
    this.next = this.directed();
    this.host.commit(formatChangeset(t, sel.start, sel.end, format, !now.has(format), this.host.pool()));
  }

  // lists are the lists of the lines the selection touches.
  lists(): string[] {
    const t = this.host.text();
    const sel = this.selection();
    return t && sel ? new Shown(t, this.host.pool()).linesOf(sel.start, sel.end).map((l) => l.list) : [];
  }

  setList(to: ListKind | '' | 'in' | 'out'): void {
    const t = this.host.text();
    const sel = this.selection();
    if (!t || !sel) return;
    const at = this.directed();
    const cs = listChangeset(t, sel.start, sel.end, (list) => nextList(list, to), this.host.author, this.host.pool());
    if (!cs) return;
    this.stay = at && { start: this.map.toScreen(at.start), end: this.map.toScreen(at.end) };
    this.typing = null;
    this.host.ownStep();
    this.host.commit(cs);
  }

  private draw(): void {
    const t = this.host.text();
    this.map = new Shown(t, this.host.pool());
    renderText(this.el, t, this.host.pool());
    this.shown = boxText(t);
    this.drawn = t ? t.text + t.attribs : '';
  }

  private keydown(ev: KeyboardEvent): void {
    ev.stopPropagation(); // the canvas has its own keys
    if (this.composing || ev.isComposing) return;
    if (ev.key === 'Escape') {
      ev.preventDefault();
      this.host.done();
      return;
    }
    if (ev.key === 'Tab' && !ev.ctrlKey && !ev.metaKey && !ev.altKey) {
      // In a list a level in or out; elsewhere it leaves the text.
      if (!this.lists().some((l) => l !== '')) return;
      ev.preventDefault();
      this.setList(ev.shiftKey ? 'out' : 'in');
      return;
    }
    if (!(ev.ctrlKey || ev.metaKey) || ev.altKey) return;
    const key = ev.key.toLowerCase();
    const format = ({ b: 'bold', i: 'italic', u: 'underline' } as Record<string, Format>)[key];
    if (format) {
      ev.preventDefault();
      this.toggle(format);
    } else if (key === 'z' || key === 'y') {
      ev.preventDefault();
      if (key === 'y' || ev.shiftKey) this.host.redo();
      else this.host.undo();
    }
  }

  private beforeInput(ev: InputEvent): void {
    if (this.composing || ev.isComposing || !ev.cancelable) return;
    const type = ev.inputType;
    if (type === 'historyUndo' || type === 'historyRedo') {
      ev.preventDefault();
      if (type === 'historyUndo') this.host.undo();
      else this.host.redo();
      return;
    }
    const format = ({
      formatBold: 'bold', formatItalic: 'italic', formatUnderline: 'underline', formatStrikeThrough: 'strikethrough',
    } as Record<string, Format>)[type];
    if (format) {
      ev.preventDefault();
      this.toggle(format);
      return;
    }
    let ins: string;
    if (type === 'insertParagraph' || type === 'insertLineBreak') ins = '\n';
    else if (type.startsWith('delete')) ins = '';
    else if (/^insert(Text|ReplacementText|FromDrop|FromPaste|FromYank)$/.test(type)) {
      ins = ev.data ?? ev.dataTransfer?.getData('text/plain') ?? '';
      if (ins === '') return;
    } else {
      if (type.startsWith('format')) ev.preventDefault();
      return;
    }
    const range = this.targetRange(ev);
    if (!range) return;
    let { start, end } = range;
    const caret = this.selection();
    if (caret && caret.start === caret.end) {
      const line = this.map.lineAt(caret.start);
      const atStart = line.marker && caret.start === line.start + 1;
      // At the start of an item, Backspace takes it out of the list before
      // it joins lines; so does Enter in an empty one.
      if (atStart && (type === 'deleteContentBackward' || (ins === '\n' && line.end === line.start + 1))) {
        ev.preventDefault();
        this.setList('out');
        return;
      }
    }
    if (ins === '' && start === end) {
      // A browser that names no range for a deletion: take one character.
      const at = this.map.toScreen(start);
      const text = this.map.text;
      if (/Backward$/.test(type)) start = this.map.toText(Math.max(0, at - lastChar(text.slice(0, at))));
      else end = this.map.toText(Math.min(text.length, at + firstChar(text.slice(at))));
    }
    ev.preventDefault();
    if (ins === '\n') {
      const t = this.host.text();
      if (!t) return;
      this.typing = null;
      const at = start + 1 + (this.map.lineAt(start).marker ? 1 : 0);
      this.next = { start: at, end: at };
      this.host.commit(breakChangeset(t, start, end, this.host.author, this.host.pool()));
      return;
    }
    this.replace(start, end, ins.replace(/\r\n?/g, '\n'));
  }

  private replaceSelection(ins: string): void {
    const sel = this.selection();
    if (sel && ins !== '') this.replace(sel.start, sel.end, ins);
  }

  private replace(from: number, to: number, ins: string): void {
    const t = this.host.text();
    if (!t || (from === to && ins === '')) return;
    const { start, end } = this.map.replaced(this.map.toScreen(from), this.map.toScreen(to), ins);
    const formats = this.typing?.at === start && ins !== '' ? this.typing.formats : undefined;
    this.typing = null;
    this.next = { start: start + ins.length, end: start + ins.length };
    this.host.commit(replaceChangeset(t, start, end, ins, this.host.author, this.host.pool(), formats));
  }

  // readBack takes over what the browser changed by itself. The deck may
  // have moved on meanwhile (someone typed during a composition), so the
  // change is measured against what was on screen.
  private readBack(): void {
    const t = this.host.text();
    if (!t) return;
    const edited = readText(this.el);
    this.drawn = '';
    const d = diffSplice(this.map.text, edited);
    if (!d) {
      this.sync();
      return;
    }
    const now = boxText(t);
    let { start, end } = this.map.replaced(d.start, d.start + d.del, d.ins);
    if (now !== this.shown) {
      start = moveCaret(this.shown, now, start);
      end = Math.max(start, moveCaret(this.shown, now, end));
    }
    this.next = { start: start + d.ins.length, end: start + d.ins.length };
    this.host.commit(replaceChangeset(t, start, end, d.ins, this.host.author, this.host.pool()));
  }

  // --- offsets -------------------------------------------------------------------

  private targetRange(ev: InputEvent): { start: number; end: number } | null {
    const r = ev.getTargetRanges?.()[0];
    if (!r) return this.selection();
    const start = this.offsetOf(r.startContainer, r.startOffset);
    const end = this.offsetOf(r.endContainer, r.endOffset);
    return start === null || end === null ? this.selection() : { start: Math.min(start, end), end: Math.max(start, end) };
  }

  selection(): { start: number; end: number } | null {
    const sel = this.el.ownerDocument.getSelection();
    if (!sel || sel.rangeCount === 0) return null;
    const r = sel.getRangeAt(0);
    const start = this.offsetOf(r.startContainer, r.startOffset);
    const end = this.offsetOf(r.endContainer, r.endOffset);
    return start === null || end === null ? null : { start, end };
  }

  // directed is the selection from where it began to where it is moving, so
  // that putting it back does not turn it round.
  private directed(): { start: number; end: number } | null {
    const sel = this.el.ownerDocument.getSelection();
    if (!sel?.anchorNode || !sel.focusNode) return null;
    const start = this.offsetOf(sel.anchorNode, sel.anchorOffset);
    const end = this.offsetOf(sel.focusNode, sel.focusOffset);
    return start === null || end === null ? null : { start, end };
  }

  private offsetOf(node: Node, offset: number): number | null {
    if (!this.el.contains(node)) return null;
    const lines = Array.from(this.el.childNodes);
    const startOf = (i: number): number => lines.slice(0, i).reduce((n, l) => n + (l.textContent ?? '').length + 1, 0);
    // The text as it is in the DOM now: longer than `shown` when an input
    // method has just added to it.
    const length = Math.max(0, startOf(lines.length) - 1);
    const clamp = (n: number): number => this.map.toText(Math.min(n, length));
    if (node === this.el) return clamp(offset >= lines.length ? length : startOf(offset));
    const i = lines.findIndex((l) => l.contains(node));
    const pre = this.el.ownerDocument.createRange();
    pre.setStart(lines[i], 0);
    pre.setEnd(node, offset);
    return clamp(startOf(i) + pre.toString().length);
  }

  select(start: number, end: number): void {
    const a = this.pointAt(start);
    const b = start === end ? a : this.pointAt(end);
    this.el.ownerDocument.getSelection()?.setBaseAndExtent(a.node, a.offset, b.node, b.offset);
  }

  private pointAt(place: number): { node: Node; offset: number } {
    let left = this.map.toScreen(place);
    for (const line of Array.from(this.el.childNodes)) {
      const len = (line.textContent ?? '').length;
      if (left <= len) {
        const walker = this.el.ownerDocument.createTreeWalker(line, NodeFilter.SHOW_TEXT);
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
          const size = n.nodeValue!.length;
          if (left <= size) return { node: n, offset: left };
          left -= size;
        }
        return { node: line, offset: 0 };
      }
      left -= len + 1;
    }
    return { node: this.el, offset: this.el.childNodes.length };
  }
}

const lastChar = (s: string): number => ([...s].pop() ?? '').length;
const firstChar = (s: string): number => ([...s.slice(0, 2)][0] ?? '').length;
