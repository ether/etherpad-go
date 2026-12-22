import { describe, expect, it } from 'vitest';
import AttributePool from './AttributePool';
import { applyToAText, applyToText, checkRep, compose, deserializeOps, follow, makeSplice, unpack } from './Changeset';
import { Placeholders, ServerText, convertChangeset, convertText, wellFormed } from './codePoints';

const pool = new AttributePool();
const me: Array<[string, string]> = [['author', 'a.me']];

// applyWire applies a changeset like the server does, one unit for each
// character (Placeholders stands in for Go's runes).
const applyWire = (cs: string, text: string): string => {
  const p = new Placeholders();
  return p.decode(applyToText(p.encodeChangeset(cs), p.encode(text)));
};

const generator = (seed: number) => {
  let s = seed;
  return (n: number): number => (s = (s * 48271) % 2147483647) % n;
};
// Emoji that share their first half (😀😁), their second (😀🤀-like pairs), and others.
const CHARS = ['a', '\n', 'ü', '😀', '😁', '🎀', '🐀', '日', '\uE001'];
const randomText = (rnd: (n: number) => number, n: number): string =>
  Array.from({ length: rnd(n) }, () => CHARS[rnd(CHARS.length)]).join('');

// diff is an edit the way the editor finds it: unit by unit, so it may cut
// characters in half.
const diff = (from: string, to: string): string => {
  let a = 0;
  while (a < Math.min(from.length, to.length) - 1 && from[a] === to[a]) a++;
  let b = 0;
  while (b < Math.min(from.length, to.length) - a - 1 && from[from.length - 2 - b] === to[to.length - 2 - b]) b++;
  return makeSplice(from, a, from.length - 1 - b - a, to.slice(a, to.length - 1 - b), me, pool);
};

describe('convertChangeset', () => {
  it('leaves texts without such characters alone', () => {
    const cs = makeSplice('abc\n', 1, 1, 'ü日', me, pool);
    expect(convertChangeset(cs, 'abc\n', 'points')).toBe(cs);
  });

  it('counts an emoji as one character on the wire', () => {
    const wire = convertChangeset(makeSplice('a\n', 1, 0, '😀b', me, pool), 'a\n', 'points');
    expect(unpack(wire)).toMatchObject({ oldLen: 2, newLen: 4, charBank: '😀b' });
    expect(applyWire(wire, 'a\n')).toBe('a😀b\n');
  });

  it('replaces characters whole that the editor cut in half', () => {
    for (const [from, to] of [['x😀y\n', 'x😁y\n'], ['x😀y\n', 'x🐀y\n'], ['😀😁\n', '😁😀\n'], ['😀\n', '😁\n']]) {
      const wire = convertChangeset(diff(from, to), from, 'points');
      checkRep(new Placeholders().encodeChangeset(wire));
      expect(applyWire(wire, from), `${from} -> ${to}`).toBe(to);
      // All that is inserted is this author's.
      for (const op of deserializeOps(unpack(wire).ops)) if (op.opcode === '+') expect(op.attribs).toBe(`*${pool.putAttrib(me[0], true).toString(36)}`);
    }
  });

  it('writing or deleting beside a similar character leaves that one alone', () => {
    for (const [from, to] of [['😀\n', '😁😀\n'], ['x😀y\n', 'x😁a😀y\n'], ['😁😀\n', '😀\n'], ['x😁a😀y\n', 'x😀y\n'], ['😀😀\n', '😀😀😀\n']]) {
      const wire = convertChangeset(diff(from, to), from, 'points');
      expect(applyWire(wire, from), `${from} -> ${to}`).toBe(to);
      const kinds = [...deserializeOps(unpack(wire).ops)].map((op) => op.opcode).filter((o) => o !== '=');
      expect(kinds, `${from} -> ${to}`).toHaveLength(1); // only an insert, or only a deletion
    }
  });

  it('random edits and compositions arrive as they were made', () => {
    const rnd = generator(5);
    for (let i = 0; i < 3000; i++) {
      const from = `${randomText(rnd, 8)}\n`;
      const mid = `${randomText(rnd, 8)}\n`;
      const to = `${randomText(rnd, 8)}\n`;
      const cs = rnd(2) ? diff(from, to) : compose(diff(from, mid), diff(mid, to), pool);
      const wire = convertChangeset(cs, from, 'points');
      checkRep(new Placeholders().encodeChangeset(wire));
      expect(applyWire(wire, from), JSON.stringify([from, to, cs, wire])).toBe(to);
      expect(applyToText(convertChangeset(wire, from, 'units'), from)).toBe(to);
    }
  });

  it('half a character left over becomes a replacement character', () => {
    const wire = convertChangeset(makeSplice('a😀\n', 2, 1, '', me, pool), 'a😀\n', 'points');
    expect(applyWire(wire, 'a😀\n')).toBe('a\uFFFD\n');
    expect(wellFormed('a\uD83D')).toBe('a\uFFFD');
  });
});

describe('ServerText', () => {
  it('follows the server while both sides write', () => {
    const rnd = generator(11);
    for (let round = 0; round < 60; round++) {
      let server = `${randomText(rnd, 6)}\n`;
      const mine = new ServerText(server);
      let base = server; // what the editor builds on
      let corrected = 0;
      for (let i = 0; i < 25; i++) {
        const edited = `${randomText(rnd, 8)}\n`;
        let cs = diff(base, edited); // what the editor holds
        let wire = mine.send(cs, null);
        // Someone else is first, a time or two.
        for (let k = rnd(3); k > 0; k--) {
          const at = [...server].slice(0, rnd([...server].length)).join('').length;
          const theirs = convertChangeset(makeSplice(server, at, 0, CHARS[rnd(CHARS.length)], [], pool), server, 'points');
          const p = new Placeholders();
          wire = p.decode(follow(p.encodeChangeset(theirs), p.encodeChangeset(wire), false, pool));
          const units = mine.receive(theirs, null);
          server = applyWire(theirs, server);
          expect(applyToText(units, base)).toBe(server);
          cs = follow(units, cs, false, pool);
          base = server;
        }
        server = applyWire(wire, server);
        base = applyToText(cs, base);
        const correction = mine.accepted();
        if (correction) base = applyToText(correction, base);
        if (correction) corrected++;
        expect(base).toBe(server);
        // The next change of someone else still fits.
        const wire2 = convertChangeset(makeSplice(server, 0, 0, '😀', [], pool), server, 'points');
        const next = mine.receive(wire2, null);
        server = applyWire(wire2, server);
        expect(applyToText(next, base)).toBe(server);
        base = server;
      }
      expect(corrected).toBeLessThan(10);
    }
  });
});

describe('attributed texts and lines', () => {
  it('convertText keeps attributes on their characters', () => {
    const units = applyToAText(makeSplice('a😀b\n', 3, 0, '🎀', me, pool), { text: 'a😀b\n', attribs: '|1+5' }, pool);
    const wire = convertText(units, 'points');
    expect(convertText(wire, 'units')).toEqual(units);
    const p = new Placeholders();
    expect(p.decodeLine(p.encode(units.text), wire.attribs)).toEqual(units);
  });

  it('Placeholders gives private-use characters back as they were', () => {
    const p = new Placeholders();
    const s = '\uE000😀\uE000🎀\uF8FF';
    expect(p.encode(s)).toHaveLength(5);
    expect(p.decode(p.encode(s))).toBe(s);
  });
});
