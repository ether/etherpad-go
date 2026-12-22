// Text lengths on the wire. The server counts characters as code points, the
// editor and Changeset.ts as UTF-16 units, where most emoji take two. What
// goes to the server or comes from it is converted here; without that, one
// emoji makes every following changeset invalid.
import AttributePool from './AttributePool';
import { applyToText, deserializeOps, follow, makeSplice, moveOpsToNewPool, pack, unpack } from './Changeset';
import Op from './Op';
import { SmartOpAssembler } from './SmartOpAssembler';
import type { AText } from './types/AText';

export type LengthUnit = 'points' | 'units';

const ASTRAL = /[\uD800-\uDFFF]/;
const LONE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/g;
const isHigh = (c: string | undefined): boolean => c !== undefined && c >= '\uD800' && c <= '\uDBFF';
const isLow = (c: string | undefined): boolean => c !== undefined && c >= '\uDC00' && c <= '\uDFFF';

// splitsPair: a cut before index i would go through the middle of a character.
export const splitsPair = (s: string, i: number): boolean => i > 0 && isLow(s[i]) && isHigh(s[i - 1]);

// wellFormed replaces halves of characters, which the server cannot store.
export const wellFormed = (s: string): string => (ASTRAL.test(s) ? s.replace(LONE, '\uFFFD') : s);

const pointsIn = (s: string): number => {
  let n = 0;
  for (let i = 0; i < s.length; i++) if (!splitsPair(s, i)) n++;
  return n;
};

// unitsFor is how many UTF-16 units `points` characters take from `at` on.
const unitsFor = (s: string, at: number, points: number): number => {
  let end = at;
  for (let i = 0; i < points && end < s.length; i++) end += splitsPair(s, end + 1) ? 2 : 1;
  return end - at;
};

// convertOps rewrites the lengths of ops. `+` runs over the bank, everything
// else over the document (an attribution, which has no bank, only over that).
function convertOps(ops: string, texts: { doc: string; bank: string | null }, to: LengthUnit): string {
  const pos = { doc: 0, bank: 0 };
  let out = '';
  for (const op of deserializeOps(ops)) {
    const which = op.opcode === '+' && texts.bank !== null ? 'bank' : 'doc';
    const text = texts[which] ?? '';
    const start = pos[which];
    const units = to === 'points' ? op.chars : unitsFor(text, start, op.chars);
    pos[which] = start + units;
    op.chars = to === 'points' ? pointsIn(text.slice(start, start + units)) : units;
    out += op.toString();
  }
  return out;
}

// convertText converts the lengths in an attributed text.
export function convertText(t: AText, to: LengthUnit): AText {
  if (!ASTRAL.test(t.text)) return t;
  return { text: t.text, attribs: convertOps(t.attribs, { doc: t.text, bank: null }, to) };
}

// cutsCharacter: some op starts or ends in the middle of a character.
function cutsCharacter(ops: Op[], before: string, bank: string): boolean {
  let doc = 0;
  let ins = 0;
  for (const op of ops) {
    if (op.opcode === '+') {
      ins += op.chars;
      if (splitsPair(bank, ins) || isLow(bank[ins - op.chars]) || isHigh(bank[ins - 1])) return true;
    } else {
      doc += op.chars;
      if (splitsPair(before, doc)) return true;
    }
  }
  return false;
}

// aroundCharacters moves single inserts and deletions that begin and end in
// the middle of a character one unit to the left, where that comes to the
// same text. Writing 😁 before 😀 looks to the editor like an insert after
// the half they share; the 😀, its formats and its author are to stay.
function aroundCharacters(ops: Op[], before: string, bank: string): { ops: Op[]; bank: string } {
  let doc = 0;
  let ins = 0;
  ops.forEach((op, i) => {
    const start = op.opcode === '+' ? ins : doc;
    if (op.opcode === '+') ins += op.chars;
    else doc += op.chars;
    const prev = ops[i - 1];
    const next = ops[i + 1];
    if (op.opcode === '=' || prev?.opcode !== '=' || (next && next.opcode !== '=')) return;
    const from = op.opcode === '+' ? doc : start;
    const half = before[from - 1];
    if (!splitsPair(before, from) || (op.opcode === '+' ? bank[ins - 1] : before[doc - 1]) !== half) return;
    if (op.opcode === '+') bank = bank.slice(0, start) + half + bank.slice(start, ins - 1) + bank.slice(ins);
    prev.chars--;
    if (next) next.chars++;
    // The next op starts one unit earlier; its end stays.
    doc--;
  });
  return { ops: ops.filter((op) => op.chars > 0), bank };
}

// wholeCharacters makes a changeset that cuts characters in half - the editor
// compares texts unit by unit, and two emoji often share their first half -
// replace them whole.
function wholeCharacters(cs: string, before: string): string {
  const u = unpack(cs);
  const all = [...deserializeOps(u.ops)];
  if (!cutsCharacter(all, before, u.charBank)) return cs;
  const moved = aroundCharacters(all, before, u.charBank);
  interface Piece {
    op: Op;
    text: string; // of an insert
    kept: boolean; // half of a character the changeset meant to keep
  }
  const pieces: Piece[] = [];
  const push = (opcode: '=' | '-' | '+', like: Op, text: string, kept = false): void => {
    if (text === '') return;
    const op = new Op(opcode);
    op.chars = text.length;
    op.lines = text.split('\n').length - 1;
    op.attribs = kept || opcode === '-' ? '' : like.attribs;
    pieces.push({ op, text: opcode === '+' ? text : '', kept });
  };
  const replaceHalf = (like: Op, half: string): void => {
    push('-', like, half, true);
    push('+', like, half, true);
  };
  let doc = 0;
  let bank = 0;
  for (const op of moved.ops) {
    if (op.opcode === '+') {
      push('+', op, moved.bank.slice(bank, bank + op.chars));
      bank += op.chars;
      continue;
    }
    let from = doc;
    let to = doc + op.chars;
    doc = to;
    if (op.opcode === '-') {
      push('-', op, before.slice(from, to));
      continue;
    }
    if (splitsPair(before, from)) {
      replaceHalf(op, before[from++]);
    }
    const tail = to > from && splitsPair(before, to) ? before[--to] : '';
    push('=', op, before.slice(from, to));
    if (tail) {
      replaceHalf(op, tail);
    }
  }
  if (splitsPair(before, doc)) {
    // The rest, which the ops leave out, is kept too.
    replaceHalf(new Op('='), before[doc]);
  }
  // A character must come from one insert: put its halves together, in the
  // one that is really new text.
  const inserts = pieces.filter((p) => p.op.opcode === '+');
  for (let i = 0; i + 1 < inserts.length; i++) {
    const [a, b] = [inserts[i], inserts[i + 1]];
    if (!isHigh(a.text[a.text.length - 1]) || !isLow(b.text[0])) continue;
    if (a.kept && !b.kept) {
      b.text = a.text + b.text;
      a.text = '';
    } else {
      a.text += b.text[0];
      b.text = b.text.slice(1);
    }
  }
  const assem = new SmartOpAssembler();
  let charBank = '';
  let newLen = before.length;
  for (const p of pieces) {
    if (p.op.opcode === '+') {
      if (p.text === '') continue;
      p.op.chars = p.text.length;
      p.op.lines = p.text.split('\n').length - 1;
      charBank += p.text;
      newLen += p.op.chars;
    } else if (p.op.opcode === '-') newLen -= p.op.chars;
    assem.append(p.op);
  }
  assem.endDocument();
  return pack(before.length, newLen, assem.toString(), charBank);
}

// convertChangeset converts the lengths in a changeset, given the text it
// applies to.
export function convertChangeset(cs: string, before: string, to: LengthUnit): string {
  if (!ASTRAL.test(before) && !ASTRAL.test(cs)) return cs;
  const u = unpack(to === 'points' ? wholeCharacters(cs, before) : cs);
  const bank = wellFormed(u.charBank);
  const ops = convertOps(u.ops, { doc: before, bank }, to);
  const oldLen = to === 'points' ? pointsIn(before) : before.length;
  let newLen = oldLen;
  for (const op of deserializeOps(ops)) newLen += op.opcode === '+' ? op.chars : op.opcode === '-' ? -op.chars : 0;
  return pack(oldLen, newLen, ops, bank);
}

// ServerText follows the text of a pad as the server has it, which is what
// the changesets in both directions apply to.
export class ServerText {
  private readonly pool = new AttributePool();
  // The changeset on its way: as the editor holds it, and as the server got
  // it. They differ where the editor cut a character in half.
  private sent: { editor: string; server: string } | null = null;

  constructor(private text: string) {}

  // send converts a changeset the editor made for the server's text.
  send(cs: string, apool: any): string {
    const wire = convertChangeset(cs, this.text, 'points');
    const editor = this.own(cs, apool);
    this.sent = { editor, server: wire === cs ? editor : this.own(convertChangeset(wire, this.text, 'units'), apool) };
    return wire;
  }

  // accepted: the server has stored what was sent. When the editor has come
  // to another text (someone wrote right beside such a character, or half of
  // one was left over), this returns the changeset that puts it right.
  accepted(): string | null {
    if (this.sent === null) return null;
    const { editor, server } = this.sent;
    this.sent = null;
    const shown = applyToText(editor, this.text);
    this.text = editor === server ? shown : applyToText(server, this.text);
    return shown === this.text ? null : replaceText(shown, this.text);
  }

  // receive converts someone else's changeset. What this client has on its
  // way moves past it, like the editor and the server move it.
  receive(cs: string, apool: any): string {
    const units = convertChangeset(cs, this.text, 'units');
    if (this.sent !== null) {
      const theirs = this.own(units, apool);
      const same = this.sent.editor === this.sent.server;
      const editor = follow(theirs, this.sent.editor, false, this.pool);
      this.sent = { editor, server: same ? editor : follow(theirs, this.sent.server, false, this.pool) };
    }
    this.text = applyToText(units, this.text);
    return units;
  }

  private own(cs: string, apool: any): string {
    return apool ? moveOpsToNewPool(cs, new AttributePool().fromJsonable(apool), this.pool) : cs;
  }
}

// replaceText is the changeset from one text to another, both ending in a
// newline, that replaces the one stretch where they differ.
function replaceText(from: string, to: string): string {
  const max = Math.min(from.length, to.length) - 1;
  let start = 0;
  while (start < max && from[start] === to[start]) start++;
  if (splitsPair(from, start) || splitsPair(to, start)) start--;
  let end = 1;
  while (end < max - start && from[from.length - 1 - end] === to[to.length - 1 - end]) end++;
  if (splitsPair(from, from.length - end) || splitsPair(to, to.length - end)) end--;
  return makeSplice(from, start, from.length - end - start, to.slice(start, to.length - end));
}

// Placeholders stands in one private-use character for each character that
// takes two units, so that texts and changesets from the server can be used
// with Changeset.ts as they are, in any order. The timeslider needs that: it
// composes changesets without knowing the texts between them.
export class Placeholders {
  private readonly codes = new Map<string, string>();
  private readonly chars = new Map<string, string>();

  encode(s: string): string {
    // Private-use characters in the text itself get a placeholder as well.
    return s.replace(/[\uD800-\uDBFF][\uDC00-\uDFFF]|[\uE000-\uF8FF]/g, (c) => {
      let code = this.codes.get(c);
      if (code === undefined) {
        if (this.codes.size > 0xf8ff - 0xe000) return '\uFFFD'; // 6400 different ones
        code = String.fromCharCode(0xe000 + this.codes.size);
        this.codes.set(c, code);
        this.chars.set(code, c);
      }
      return code;
    });
  }

  encodeChangeset(cs: string): string {
    const bank = cs.indexOf('$') + 1;
    return bank === 0 ? cs : cs.slice(0, bank) + this.encode(cs.slice(bank));
  }

  decode(s: string): string {
    return s.replace(/[\uE000-\uF8FF]/g, (c) => this.chars.get(c) ?? c);
  }

  // decodeLine gives a line and its attribution back in this client's units.
  decodeLine(line: string, attribs: string): AText {
    return convertText({ text: this.decode(line), attribs }, 'units');
  }
}
