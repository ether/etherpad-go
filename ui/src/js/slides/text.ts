// Text helpers for slide boxes: turning an edit of the plain text into a
// changeset, formatting a range, drawing an attributed text, keeping a caret
// in place when the text changes under it.
import AttributeMap from '../AttributeMap';
import type AttributePool from '../AttributePool';
import { Builder } from '../Builder';
import { splitsPair } from '../codePoints';
import { deserializeOps, inverse, makeSplice, pack, splitAttributionLines, unpack } from '../Changeset';
import type { AText } from '../types/AText';

// boxText is what a box shows: its text without the final newline every
// attributed text ends with.
export const boxText = (t: AText | undefined): string => (t ? t.text.slice(0, -1) : '');

// A list line starts with a marker, a '*' of its own that says which list. It
// is part of the text but not shown, so a place on screen and a place in the
// text differ by the markers in front of it.
export interface Line {
  start: number;
  end: number; // without the newline
  marker: boolean;
  list: string; // as in a pad: bullet1, number2, indent1; '' for none
}

// Shown maps between the text and what is on screen.
export class Shown {
  readonly text: string;
  readonly lines: Line[] = [];
  private readonly markers: number[] = [];

  constructor(t: AText | undefined, pool: AttributePool) {
    const text = boxText(t);
    const lists = new Map<number, string>();
    let pos = 0;
    for (const op of deserializeOps(t?.attribs ?? '')) {
      const m = AttributeMap.fromString(op.attribs, pool);
      if (m.get('lmkr')) {
        for (let i = pos; i < pos + op.chars && i < text.length; i++) {
          if (text[i] !== '*') continue;
          this.markers.push(i);
          lists.set(i, m.get('list') ?? '');
        }
      }
      pos += op.chars;
    }
    let out = '';
    let from = 0;
    for (const i of this.markers) {
      out += text.slice(from, i);
      from = i + 1;
    }
    this.text = out + text.slice(from);
    let start = 0;
    for (const line of text.split('\n')) {
      this.lines.push({ start, end: start + line.length, marker: lists.has(start), list: lists.get(start) ?? '' });
      start += line.length + 1;
    }
  }

  // toText is the place in the text of one on screen, behind any marker.
  toText(at: number): number {
    for (const i of this.markers) {
      if (i > at) break;
      at++;
    }
    return at;
  }

  toScreen(at: number): number {
    return at - this.markers.filter((i) => i < at).length;
  }

  lineAt(at: number): Line {
    return this.lines.find((l) => at <= l.end) ?? this.lines[this.lines.length - 1];
  }

  // linesOf are the lines a range touches; not the one it ends in front of.
  linesOf(start: number, end: number): Line[] {
    return this.lines.filter((l) => l.end >= start && (start === end ? l.start <= end : l.start + (l.marker ? 1 : 0) < end || l.start <= start));
  }

  // replaced is what goes when `ins` takes the place of a stretch on screen.
  // Whole lines go with their own marker and leave that of the next line;
  // when lines are joined, the marker between them goes.
  replaced(start: number, end: number, ins: string): { start: number; end: number } {
    const from = this.toText(start);
    if (start === end) return { start: from, end: from };
    const to = this.toText(end);
    const first = this.lineAt(from);
    const last = this.lineAt(to);
    const whole = (ins === '' || ins.endsWith('\n')) && first !== last
      && from === first.start + (first.marker ? 1 : 0) && to === last.start + (last.marker ? 1 : 0);
    return whole ? { start: first.start, end: last.start } : { start: from, end: to };
  }
}

export const MAX_LEVEL = 8;
export type ListKind = 'bullet' | 'number' | 'indent';

export const listOf = (list: string): { kind: ListKind; level: number } | null => {
  const m = /^([a-z]+)([0-9]+)$/.exec(list);
  if (!m) return null;
  const kind = m[1] === 'number' || m[1] === 'indent' ? m[1] : 'bullet';
  return { kind, level: Math.max(1, Number(m[2])) };
};

// labels are what stands in front of the lines: a bullet, the number, or
// nothing. A level counts on until a line of a lower level, or another kind.
export function labels(lists: string[]): string[] {
  let count: number[] = [];
  return lists.map((list) => {
    const l = listOf(list);
    if (!l) {
      count = [];
      return '';
    }
    count.length = Math.min(count.length, l.level);
    if (l.kind !== 'number') {
      count.length = Math.min(count.length, l.level - 1);
      return l.kind === 'bullet' ? '•' : '';
    }
    count[l.level - 1] = (count[l.level - 1] ?? 0) + 1;
    return `${count[l.level - 1]}.`;
  });
}

// plainText is a text for places without formatting.
export function plainText(t: AText | undefined, pool: AttributePool): string {
  const shown = new Shown(t, pool);
  const text = boxText(t);
  const marks = labels(shown.lines.map((l) => l.list));
  return shown.lines
    .map((l, i) => '  '.repeat(Math.max(0, (listOf(l.list)?.level ?? 1) - 1)) + (marks[i] ? `${marks[i]} ` : '') + text.slice(l.start + (l.marker ? 1 : 0), l.end))
    .join('\n');
}

const markerAttribs = (list: string, author: string): Array<[string, string]> => [
  ...(author ? [['author', author] as [string, string]] : []),
  ['insertorder', 'first'], ['lmkr', '1'], ['list', list],
];

// listChangeset gives the lines a range touches another list each ('' for
// none); null when nothing changes.
export function listChangeset(
  t: AText, start: number, end: number, next: (list: string) => string, author: string, pool: AttributePool,
): string | null {
  const b = new Builder(t.text.length);
  let pos = 0;
  let changed = false;
  for (const l of new Shown(t, pool).linesOf(start, end)) {
    const list = next(l.list);
    if (list === l.list) continue;
    changed = true;
    b.keepText(t.text.slice(pos, l.start));
    pos = l.start;
    if (list === '') {
      b.remove(1, 0);
      pos++;
    } else if (l.marker) {
      b.keep(1, 0, [['list', list]], pool);
      pos++;
    } else b.insert('*', markerAttribs(list, author), pool);
  }
  return changed ? b.toString() : null;
}

// breakChangeset puts a line break in place of a range. In a list the new
// line is another item.
export function breakChangeset(t: AText, start: number, end: number, author: string, pool: AttributePool): string {
  const { list } = new Shown(t, pool).lineAt(start);
  const gone = t.text.slice(start, end);
  const lines = gone.lastIndexOf('\n') + 1;
  const b = new Builder(t.text.length).keepText(t.text.slice(0, start));
  if (lines > 0) b.remove(lines, gone.split('\n').length - 1);
  if (gone.length > lines) b.remove(gone.length - lines, 0);
  b.insert('\n', author ? [['author', author]] : '', pool);
  if (list) b.insert('*', markerAttribs(list, author), pool);
  return b.toString();
}

// diffSplice finds the one stretch where two texts differ.
export function diffSplice(before: string, after: string): { start: number; del: number; ins: string } | null {
  if (before === after) return null;
  let start = 0;
  const max = Math.min(before.length, after.length);
  while (start < max && before[start] === after[start]) start++;
  let endB = before.length;
  let endA = after.length;
  while (endB > start && endA > start && before[endB - 1] === after[endA - 1]) {
    endB--;
    endA--;
  }
  // Never cut a surrogate pair in two.
  if (splitsPair(before, start) || splitsPair(after, start)) start--;
  if (splitsPair(before, endB) || splitsPair(after, endA)) {
    endB++;
    endA++;
  }
  return { start, del: endB - start, ins: after.slice(start, endA) };
}

// editChangeset is the changeset that turns the box text of `atext` into
// `next`, the inserted text formatted like its surroundings and attributed to
// `author`; null when nothing changed.
export function editChangeset(atext: AText, next: string, author: string, pool: AttributePool): string | null {
  const d = diffSplice(boxText(atext), next);
  if (!d) return null;
  return replaceChangeset(atext, d.start, d.start + d.del, d.ins, author, pool);
}

export type Format = 'bold' | 'italic' | 'underline' | 'strikethrough';
export const FORMATS: Format[] = ['bold', 'italic', 'underline', 'strikethrough'];

// formatsAt lists the formats of the character at an index.
function formatsAt(t: AText, index: number, pool: AttributePool): Set<Format> {
  let pos = 0;
  for (const op of deserializeOps(t.attribs)) {
    pos += op.chars;
    if (index < pos) {
      const m = AttributeMap.fromString(op.attribs, pool);
      return new Set(FORMATS.filter((f) => m.get(f) === 'true'));
    }
  }
  return new Set();
}

// formatsForInsert is how text typed at a position looks: like the character
// before it on its line, else like the one after it.
export function formatsForInsert(t: AText, at: number, pool: AttributePool): Set<Format> {
  if (at > 0 && t.text[at - 1] !== '\n' && !new Shown(t, pool).lines.some((l) => l.marker && l.start === at - 1)) {
    return formatsAt(t, at - 1, pool);
  }
  if (at < t.text.length && t.text[at] !== '\n') return formatsAt(t, at, pool);
  return new Set();
}

// formatsOfRange lists the formats every character of a range has.
export function formatsOfRange(t: AText, start: number, end: number, pool: AttributePool): Set<Format> {
  const all = new Set(FORMATS);
  let pos = 0;
  let any = false;
  for (const op of deserializeOps(t.attribs)) {
    const from = Math.max(pos, start);
    const to = Math.min(pos + op.chars, end);
    pos += op.chars;
    if (from >= to || t.text.slice(from, to).replace(/\n/g, '') === '') continue;
    const m = AttributeMap.fromString(op.attribs, pool);
    if (m.get('lmkr')) continue;
    any = true;
    for (const f of FORMATS) if (m.get(f) !== 'true') all.delete(f);
  }
  return any ? all : new Set();
}

// replaceChangeset replaces a range of the box text; the new text gets
// `formats`, by default those of its surroundings.
export function replaceChangeset(
  t: AText, start: number, end: number, ins: string, author: string, pool: AttributePool, formats = formatsForInsert(t, end > start ? start + 1 : start, pool),
): string {
  const attribs: Array<[string, string]> = [...formats].map((f) => [f, 'true']);
  if (author) attribs.push(['author', author]);
  return makeSplice(t.text, start, end - start, ins, attribs, pool);
}

// formatChangeset sets or clears a format on a range.
export function formatChangeset(t: AText, start: number, end: number, format: Format, on: boolean, pool: AttributePool): string {
  const b = new Builder(t.text.length).keepText(t.text.slice(0, start));
  let pos = start;
  const set = (to: number): void => {
    if (to > pos) b.keepText(t.text.slice(pos, to), [[format, on ? 'true' : '']], pool);
    pos = Math.max(pos, to);
  };
  // The markers of lists are not letters.
  for (const l of new Shown(t, pool).linesOf(start, end)) {
    if (!l.marker || l.start < start || l.start >= end) continue;
    set(l.start);
    b.keepText('*');
    pos++;
  }
  set(end);
  return b.toString();
}

// cleanOps drops other people's authorship from the ops of an
// attribution or changeset body.
function cleanOps(ops: string, pool: AttributePool, me: string): string {
  let out = '';
  for (const op of deserializeOps(ops)) {
    const m = AttributeMap.fromString(op.attribs, pool);
    const author = m.get('author');
    if (author !== undefined && author !== me && author !== '') m.delete('author');
    op.attribs = m.toString();
    out += op.toString();
  }
  return out;
}

// inverseChangeset undoes cs, which was made for the text t. Text it brings
// back carries no other person's name: the server takes that from nobody.
export function inverseChangeset(cs: string, t: AText, pool: AttributePool, me: string): string {
  const lines = t.text.match(/[^\n]*\n/g) ?? [];
  const alines = splitAttributionLines(t.attribs, t.text);
  const u = unpack(inverse(cs, lines, alines, pool));
  return pack(u.oldLen, u.newLen, cleanOps(u.ops, pool, me), u.charBank);
}

// moveCaret keeps a caret on the same character when the text around it
// changes from `before` to `after`.
export function moveCaret(before: string, after: string, caret: number): number {
  const d = diffSplice(before, after);
  if (!d) return caret;
  if (caret <= d.start) return caret;
  if (caret >= d.start + d.del) return caret + d.ins.length - d.del;
  return d.start + d.ins.length;
}

// withoutForeignAuthors rewrites a text so it names no author but `me`:
// copied text is pasted as one's own, which is what the server accepts.
export function withoutForeignAuthors(t: AText, pool: AttributePool, me: string): AText {
  return { text: t.text, attribs: cleanOps(t.attribs, pool, me) };
}

export interface Run {
  text: string;
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
}

// runs splits a text into lines of formatted runs. The line marker of list
// lines (a '*' carrying lmkr) is dropped.
export function runs(t: AText | undefined, pool: AttributePool): Run[][] {
  const lines: Run[][] = [[]];
  if (!t) return lines;
  let pos = 0;
  for (const op of deserializeOps(t.attribs)) {
    const chunk = t.text.slice(pos, pos + op.chars);
    pos += op.chars;
    const m = AttributeMap.fromString(op.attribs, pool);
    const fmt = {
      bold: m.get('bold') === 'true',
      italic: m.get('italic') === 'true',
      underline: m.get('underline') === 'true',
      strike: m.get('strikethrough') === 'true',
    };
    const lmkr = m.has('lmkr');
    const parts = chunk.split('\n');
    parts.forEach((part, i) => {
      if (i > 0) lines.push([]);
      const text = lmkr ? part.replace(/\*/g, '') : part;
      if (text) lines[lines.length - 1].push({ text, ...fmt });
    });
  }
  // The final newline ends the last line rather than opening a new one.
  if (lines.length > 1 && lines[lines.length - 1].length === 0) lines.pop();
  return lines;
}

// renderText fills el with the lines of a text.
export function renderText(el: HTMLElement, t: AText | undefined, pool: AttributePool): void {
  el.textContent = '';
  const lists = new Shown(t, pool).lines.map((l) => l.list);
  const marks = labels(lists);
  runs(t, pool).forEach((line, i) => {
    const div = document.createElement('div');
    div.className = 'sl-line';
    const list = listOf(lists[i] ?? '');
    if (list) {
      // Drawn by the style sheet: not part of what a browser edits.
      div.classList.add('sl-li');
      div.dataset.mark = marks[i];
      div.style.setProperty('--level', String(Math.min(list.level, MAX_LEVEL)));
    }
    if (line.length === 0) div.appendChild(document.createElement('br'));
    for (const r of line) {
      const node = document.createElement('span');
      node.textContent = r.text;
      if (r.bold) node.style.fontWeight = '700';
      if (r.italic) node.style.fontStyle = 'italic';
      const deco = [r.underline ? 'underline' : '', r.strike ? 'line-through' : ''].filter(Boolean).join(' ');
      if (deco) node.style.textDecoration = deco;
      div.appendChild(node);
    }
    el.appendChild(div);
  });
}
