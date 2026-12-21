// Text helpers for slide boxes: turning an edit of the plain text into a
// changeset, formatting a range, drawing an attributed text, keeping a caret
// in place when the text changes under it, and translating lengths for the
// server (which counts code points where JavaScript counts UTF-16 units).
import AttributeMap from '../AttributeMap';
import type AttributePool from '../AttributePool';
import { Builder } from '../Builder';
import { deserializeOps, inverse, makeSplice, pack, splitAttributionLines, unpack } from '../Changeset';
import type { AText } from '../types/AText';

// boxText is what a box shows: its text without the final newline every
// attributed text ends with.
export const boxText = (t: AText | undefined): string => (t ? t.text.slice(0, -1) : '');

const ASTRAL = /[\uD800-\uDFFF]/;
const isLow = (s: string, i: number): boolean => i > 0 && i < s.length && /[\uDC00-\uDFFF]/.test(s[i]) && /[\uD800-\uDBFF]/.test(s[i - 1]);

// convertOps rewrites the lengths of ops between UTF-16 units (here) and
// code points (the server). `source` gives the text an op runs over.
function convertOps(ops: string, texts: { doc: string; bank: string }, to: 'points' | 'units'): string {
  const pos = { doc: 0, bank: 0 };
  let out = '';
  for (const op of deserializeOps(ops)) {
    const which = op.opcode === '+' && texts.bank !== '' ? 'bank' : 'doc';
    const text = texts[which];
    const start = pos[which];
    let end = start;
    if (to === 'points') end = start + op.chars;
    else for (let i = 0; i < op.chars && end < text.length; i++) end += text.codePointAt(end)! > 0xffff ? 2 : 1;
    pos[which] = end;
    op.chars = to === 'points' ? [...text.slice(start, end)].length : end - start;
    out += op.toString();
  }
  return out;
}

// convertText converts an attributed text's lengths; convertChangeset a
// changeset's, given the text it applies to.
export function convertText(t: AText, to: 'points' | 'units'): AText {
  if (!ASTRAL.test(t.text)) return t;
  return { text: t.text, attribs: convertOps(t.attribs, { doc: t.text, bank: '' }, to) };
}

export function convertChangeset(cs: string, before: string, to: 'points' | 'units'): string {
  const u = unpack(cs);
  if (!ASTRAL.test(before) && !ASTRAL.test(u.charBank)) return cs;
  const len = (s: string): number => (to === 'points' ? [...s].length : s.length);
  const ops = convertOps(u.ops, { doc: before, bank: u.charBank }, to);
  let newLen = len(before);
  for (const op of deserializeOps(ops)) newLen += op.opcode === '+' ? op.chars : op.opcode === '-' ? -op.chars : 0;
  return pack(len(before), newLen, ops, u.charBank);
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
  if (isLow(before, start) || isLow(after, start)) start--;
  if (isLow(before, endB) || isLow(after, endA)) {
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
  if (at > 0 && t.text[at - 1] !== '\n') return formatsAt(t, at - 1, pool);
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
    any = true;
    const m = AttributeMap.fromString(op.attribs, pool);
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
  return new Builder(t.text.length)
    .keepText(t.text.slice(0, start))
    .keepText(t.text.slice(start, end), [[format, on ? 'true' : '']], pool)
    .toString();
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
      const text = lmkr && part === '*' ? '' : part;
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
  for (const line of runs(t, pool)) {
    const div = document.createElement('div');
    div.className = 'sl-line';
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
  }
}
