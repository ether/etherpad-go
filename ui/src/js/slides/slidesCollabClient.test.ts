import { describe, expect, it, vi } from 'vitest';
import { Deck, internOp, newSlide, withPool, type ElementPatch, type Op } from './model';
import { transform } from './rebase';
import { SlidesCollabClient, convertOp } from './slidesCollabClient';
import { invertOp } from './undo';
import { convertChangeset } from '../codePoints';
import {
  Shown, boxText, breakChangeset, editChangeset, formatChangeset, formatsForInsert, formatsOfRange, labels, listChangeset, moveCaret, plainText,
  replaceChangeset, runs, withoutForeignAuthors,
} from './text';

// A server like lib/slides: it rebases an op past everything stored since
// its base (transform, with the same tie-break the Go server uses), numbers
// attributes in its own pool, and broadcasts. On the wire texts are measured
// in code points, like in Go.
class FakeServer {
  deck: Deck;
  log: Op[] = [];
  clients: Array<{ c: SlidesCollabClient; inbox: Array<() => void> }> = [];

  history: Deck[] = []; // the deck at each revision
  seen = new Map<string, number>();

  constructor(deck: Deck) {
    this.deck = deck;
  }

  private at(rev: number): Deck {
    return rev < this.history.length ? this.history[rev] : this.deck;
  }

  submit(from: number, wire: Op): void {
    if (this.seen.has(wire.cid!)) {
      this.clients[from].inbox.push(() => this.clients[from].c.onAccept(this.seen.get(wire.cid!)!, wire.cid));
      return;
    }
    let op = convertOp(internOp(wire, this.deck.pool), this.at(wire.baseRev!), 'units');
    for (const applied of this.log.slice(op.baseRev ?? 0)) op = transform(op, applied, this.deck);
    if (!op.noop && !invertOp(this.deck, op, '')) op = { ...op, noop: true }; // Normalize
    const before = this.deck.clone();
    this.history.push(before);
    this.deck.apply(op);
    this.log.push(op);
    const rev = this.log.length;
    this.seen.set(op.cid!, rev);
    const out = withPool(convertOp(op, before, 'points'), this.deck.pool);
    this.clients.forEach((cl, i) => {
      if (i === from) cl.inbox.push(() => cl.c.onAccept(rev, op.cid));
      else cl.inbox.push(() => cl.c.onRemote(JSON.parse(JSON.stringify(out)), rev));
    });
  }

  connect(me = ''): SlidesCollabClient {
    const data = JSON.parse(JSON.stringify({ ...this.deck, pool: this.deck.pool.toJsonable() }));
    const slot = { c: null as unknown as SlidesCollabClient, inbox: [] as Array<() => void> };
    const queue: Op[] = [];
    slot.c = new SlidesCollabClient(Deck.fromData(data), this.log.length, 0, {
      send: (op) => queue.push(JSON.parse(JSON.stringify(op))),
    }, me);
    this.clients.push(slot);
    (slot.c as unknown as { outbox: Op[] }).outbox = queue;
    return slot.c;
  }

  // deliver runs every queued message: client sends reach the server in the
  // order given, then each client gets its inbox.
  pump(order: number[]): void {
    for (let round = 0; round < 50; round++) {
      let moved = false;
      for (const i of order) {
        const out = (this.clients[i].c as unknown as { outbox: Op[] }).outbox;
        while (out.length) {
          this.submit(i, out.shift()!);
          moved = true;
        }
      }
      for (const cl of this.clients) {
        while (cl.inbox.length) {
          cl.inbox.shift()!();
          moved = true;
        }
      }
      if (!moved) return;
    }
  }
}

const startDeck = (): Deck => {
  const d = new Deck();
  d.slides = [newSlide('s1', 'title', d.width, d.height)];
  return d;
};

const type = (c: SlidesCollabClient, author: string, element: string, next: string): void => {
  const t = c.display.textOf('s1', element)!;
  const cs = editChangeset(t, next, author, c.display.pool);
  if (cs) c.applyLocal({ type: 'text', slide: 's1', element, changeset: cs });
};

describe('SlidesCollabClient', () => {
  it('two people typing in one box converge without losing text', () => {
    const server = new FakeServer(startDeck());
    const a = server.connect();
    const b = server.connect();
    type(a, 'a.alice', 'title', 'Hello');
    type(b, 'a.bob', 'title', 'World');
    type(a, 'a.alice', 'title', 'Hello there');
    server.pump([0, 1]);
    type(b, 'a.bob', 'title', boxText(b.display.textOf('s1', 'title')) + '!');
    server.pump([1, 0]);
    const want = boxText(server.deck.textOf('s1', 'title'));
    expect(boxText(a.display.textOf('s1', 'title'))).toBe(want);
    expect(boxText(b.display.textOf('s1', 'title'))).toBe(want);
    // Bob typed at the spot where Alice went on typing.
    expect(want).toContain('Hello');
    expect(want).toContain(' there');
    expect(want).toContain('World');
    expect(want.endsWith('!')).toBe(true);
    expect(a.hasPending()).toBe(false);
  });

  it('moves, recolours and deletes converge', () => {
    const server = new FakeServer(startDeck());
    const a = server.connect();
    const b = server.connect();
    a.applyLocal({ type: 'setElement', slide: 's1', element: 'title', props: { x: 10 } });
    b.applyLocal({ type: 'setElement', slide: 's1', element: 'title', props: { color: '#ff0000' } });
    b.applyLocal({ type: 'addSlide', slide: 's2', index: 1, slideData: newSlide('s2', 'blank', 1920, 1080) });
    a.applyLocal({ type: 'moveSlide', slide: 's1', index: 5 });
    server.pump([0, 1]);
    const titleOf = (d: Deck) => d.element('s1', 'title');
    for (const c of [a, b]) {
      expect(titleOf(c.display)?.x).toBe(10);
      expect(titleOf(c.display)?.color).toBe('#ff0000');
      expect(c.display.slides.map((s) => s.id)).toEqual(server.deck.slides.map((s) => s.id));
    }
  });

  it('typing into a box someone deletes is dropped everywhere', () => {
    const server = new FakeServer(startDeck());
    const a = server.connect();
    const b = server.connect();
    a.applyLocal({ type: 'deleteElement', slide: 's1', element: 'subtitle' });
    type(b, 'a.bob', 'subtitle', 'gone soon');
    server.pump([0, 1]);
    expect(a.display.element('s1', 'subtitle')).toBeUndefined();
    expect(b.display.element('s1', 'subtitle')).toBeUndefined();
    expect(b.hasPending()).toBe(false);
  });

  it('bursts of typing go out as one op', () => {
    const server = new FakeServer(startDeck());
    const a = server.connect();
    for (const s of ['H', 'He', 'Hel', 'Hell', 'Hello']) type(a, 'a.alice', 'title', s);
    // The first keystroke is in flight, the rest wait as one op.
    expect((a as unknown as { outbox: Op[] }).outbox.length).toBe(1);
    server.pump([0]);
    expect(server.log.length).toBe(2);
    expect(boxText(server.deck.textOf('s1', 'title'))).toBe('Hello');
  });
});

describe('history', () => {
  const title = (c: SlidesCollabClient): string => boxText(c.display.textOf('s1', 'title'));

  it('undoes and redoes edits of every kind', async () => {
    const server = new FakeServer(startDeck());
    const a = server.connect('a.alice');
    const step = async (op: Op): Promise<void> => {
      a.applyLocal(op);
      await Promise.resolve();
    };
    const states = [JSON.stringify(a.display.slides)];
    const ops: Op[] = [
      { type: 'setElement', slide: 's1', element: 'title', props: { x: 5, fill: '#112233', rot: 30 } },
      { type: 'addSlide', slide: 's2', index: 1, slideData: newSlide('s2', 'title-content', 1920, 1080) },
      { type: 'moveSlide', slide: 's2', index: 0 },
      { type: 'moveElement', slide: 's2', element: 'body', index: 0 },
      { type: 'deleteElement', slide: 's1', element: 'title' },
      { type: 'deleteSlide', slide: 's1' },
    ];
    for (const op of ops) {
      await step(op);
      states.push(JSON.stringify(a.display.slides));
    }
    const done = states[states.length - 1];
    const plain = (json: string) => JSON.stringify(JSON.parse(json, (_k, v) => (v === '' || v === 0 ? undefined : v)));
    for (let i = states.length - 2; i >= 0; i--) {
      a.undo();
      expect(plain(JSON.stringify(a.display.slides))).toBe(plain(states[i]));
    }
    expect(a.canUndo()).toBe(false);
    while (a.canRedo()) a.redo();
    expect(plain(JSON.stringify(a.display.slides))).toBe(plain(done));
    server.pump([0]);
    expect(plain(JSON.stringify(server.deck.slides))).toBe(plain(done));
  });

  it('undoing my typing leaves what others typed since', async () => {
    const server = new FakeServer(startDeck());
    const a = server.connect('a.alice');
    const b = server.connect('a.bob');
    type(a, 'a.alice', 'title', 'Hello');
    await Promise.resolve();
    server.pump([0, 1]);
    type(b, 'a.bob', 'title', 'Bob: Hello');
    type(b, 'a.bob', 'title', 'Bob: Hello, all');
    server.pump([0, 1]);
    a.undo();
    server.pump([0, 1]);
    expect(title(a)).toBe('Bob: , all');
    expect(title(b)).toBe('Bob: , all');
    a.redo();
    server.pump([0, 1]);
    expect(title(b)).toBe('Bob: Hello, all');
    expect(title(a)).toBe(title(b));
  });

  it('bringing back a box others wrote in claims nobody else\'s name', async () => {
    const server = new FakeServer(startDeck());
    const a = server.connect('a.alice');
    const b = server.connect('a.bob');
    type(b, 'a.bob', 'title', 'by Bob');
    server.pump([0, 1]);
    a.applyLocal({ type: 'deleteElement', slide: 's1', element: 'title' });
    await Promise.resolve();
    a.undo();
    const sent = (a as unknown as { outbox: Op[]; pending: Op[] }).pending;
    expect(JSON.stringify(withPool(sent[1], a.display.pool).pool ?? {})).not.toContain('a.bob');
    server.pump([0, 1]);
    expect(title(b)).toBe('by Bob');
  });
});

describe('undo next to other people\'s edits', () => {
  const setup = () => {
    const server = new FakeServer(startDeck());
    const a = server.connect('a.alice');
    const b = server.connect('a.bob');
    const set = (c: SlidesCollabClient, props: ElementPatch): void =>
      c.applyLocal({ type: 'setElement', slide: 's1', element: 'title', props });
    const box = (c: SlidesCollabClient) => c.display.element('s1', 'title');
    return { server, a, b, set, box };
  };
  const tick = (): Promise<void> => Promise.resolve();

  it('keeps a property someone set after me, and undoes the rest', async () => {
    const { server, a, b, set, box } = setup();
    const y = box(a)!.y;
    set(a, { x: 1, y: 1 });
    await tick();
    server.pump([0, 1]);
    set(b, { x: 2 });
    server.pump([0, 1]);
    a.undo();
    server.pump([0, 1]);
    expect(box(b)).toMatchObject({ x: 2, y });
    expect(box(a)).toMatchObject({ x: 2, y });
  });

  it('goes back to their value when mine was stored after it', async () => {
    const { server, a, b, set, box } = setup();
    set(a, { color: '#000001' });
    await tick();
    server.pump([0, 1]);
    set(b, { x: 2 });
    set(a, { x: 1 });
    await tick();
    server.pump([1, 0]); // Bob's first
    expect(box(b)!.x).toBe(1);
    a.undo();
    server.pump([0, 1]);
    expect(box(b)!.x).toBe(2);
    a.undo();
    server.pump([0, 1]);
    expect(box(b)).toMatchObject({ x: 2, color: '' });
  });

  it('several of my edits before theirs arrives undo one by one', async () => {
    const { server, a, b, set, box } = setup();
    set(b, { x: 7 });
    set(a, { x: 1 });
    await tick();
    set(a, { x: 2 });
    await tick();
    server.pump([1, 0]);
    a.undo();
    server.pump([0, 1]);
    expect(box(b)!.x).toBe(1);
    a.undo();
    server.pump([0, 1]);
    expect(box(b)!.x).toBe(7);
  });

  it('brings a deleted box back with what others did to it meanwhile', async () => {
    const { server, a, b, set, box } = setup();
    type(a, 'a.alice', 'title', 'Hello');
    await tick();
    server.pump([0, 1]);
    set(b, { color: '#ff0000' });
    a.applyLocal({ type: 'deleteElement', slide: 's1', element: 'title' });
    await tick();
    server.pump([1, 0]);
    a.undo();
    server.pump([0, 1]);
    expect(box(b)).toMatchObject({ color: '#ff0000' });
    expect(boxText(box(b)!.text)).toBe('Hello');

    // The same with text, and with the undo already waiting to be sent.
    type(b, 'a.bob', 'title', 'Hello Bob');
    a.applyLocal({ type: 'deleteElement', slide: 's1', element: 'title' });
    await tick();
    a.undo();
    server.pump([1, 0]);
    expect(boxText(box(b)!.text)).toBe('Hello Bob');
    expect(boxText(box(a)!.text)).toBe('Hello Bob');
    a.undo(); // Alice's typing
    server.pump([0, 1]);
    expect(boxText(box(b)!.text)).toBe(' Bob');
  });
});

describe('delivery', () => {
  it('an op without an answer goes out again and is stored once', () => {
    vi.useFakeTimers();
    try {
      const server = new FakeServer(startDeck());
      const a = server.connect();
      type(a, 'a.alice', 'title', 'Hi');
      const out = (a as unknown as { outbox: Op[] }).outbox;
      out.length = 0; // lost on the way
      vi.advanceTimersByTime(10_000);
      expect(out.length).toBe(1);
      vi.advanceTimersByTime(10_000);
      expect(out.length).toBe(2);
      server.pump([0]);
      expect(server.log.length).toBe(1);
      expect(a.hasPending()).toBe(false);
      vi.advanceTimersByTime(60_000);
      expect(out.length).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('edits made offline survive a deck that was started over', () => {
    const server = new FakeServer(startDeck());
    const a = server.connect('a.alice');
    a.disconnected();
    type(a, 'a.alice', 'title', 'offline');
    a.applyLocal({ type: 'addSlide', slide: 's9', index: 1, slideData: newSlide('s9', 'blank', 1920, 1080) });
    const fresh = new FakeServer(startDeck());
    const a2 = fresh.connect('a.alice');
    expect(a2.requeue(a.unconfirmed())).toBe(0);
    fresh.pump([0]);
    expect(boxText(fresh.deck.textOf('s1', 'title'))).toBe('offline');
    expect(fresh.deck.slideById('s9')).toBeDefined();
  });

  it('offline typing merges with a text that changed on the server', () => {
    const server = new FakeServer(startDeck());
    const a = server.connect('a.alice');
    type(a, 'a.alice', 'title', 'The plan');
    server.pump([0]);
    a.disconnected();
    type(a, 'a.alice', 'title', 'The plan for May');
    const fresh = new FakeServer(server.deck.clone());
    const b = fresh.connect('a.bob');
    type(b, 'a.bob', 'title', 'Draft: The plan');
    fresh.pump([0]);
    const a2 = fresh.connect('a.alice');
    expect(a2.requeue(a.unconfirmed())).toBe(0);
    fresh.pump([0, 1]);
    expect(boxText(fresh.deck.textOf('s1', 'title'))).toBe('Draft: The plan for May');
  });

  it('random edits of three people converge', () => {
    for (const start of [7, 11, 99, 1234, 4242]) randomEdits(start);
  });

  const randomEdits = (start: number): void => {
    let seed = start;
    const rnd = (n: number): number => (seed = (seed * 48271) % 2147483647) % n;
    const server = new FakeServer(startDeck());
    const cs = ['a.a', 'a.b', 'a.c'].map((n) => server.connect(n));
    for (let i = 0; i < 400; i++) {
      const who = rnd(3);
      const c = cs[who];
      const box = rnd(2) ? 'title' : 'subtitle';
      const t = c.display.textOf('s1', box);
      const kind = rnd(15);
      if (kind === 0 && c.canUndo()) c.undo();
      else if (kind === 1 && c.canRedo()) c.redo();
      else if (kind === 2 && box === 'subtitle') c.applyLocal({ type: 'deleteElement', slide: 's1', element: box });
      else if (kind >= 13) {
        c.applyLocal({ type: 'setElement', slide: 's1', element: box, props: rnd(2) ? { x: rnd(50) } : { x: rnd(50), y: rnd(50) } });
      } else if (t) {
        const chars = [...boxText(t)];
        const at = rnd(chars.length + 1);
        const next = [...chars.slice(0, at), ['x', '😀', '\n', 'ü'][rnd(4)], ...chars.slice(at + rnd(3))].join('');
        if (kind === 3 && chars.length > 0) {
          c.applyLocal({ type: 'text', slide: 's1', element: box, changeset: formatChangeset(t, 0, t.text.length - 1, 'bold', !!rnd(2), c.display.pool) });
        } else type(c, ['a.a', 'a.b', 'a.c'][who], box, next);
      }
      if (rnd(4) === 0) server.pump([rnd(3)]);
    }
    server.pump([0, 1, 2]);
    const shape = (d: Deck): string =>
      JSON.stringify(d.slides[0].elements.map((e) => [e.id, e.x, e.y, runs(e.text, d.pool)]));
    for (const c of cs) {
      expect(c.hasPending()).toBe(false);
      expect(shape(c.display)).toBe(shape(server.deck));
    }
  };
});

describe('text helpers', () => {
  it('lengths are converted for the server and back', () => {
    const d = new Deck();
    const t = { text: 'a😀b\n', attribs: '|1+5' };
    const cs = replaceChangeset(t, 3, 4, '🎉!', 'a.me', d.pool);
    const wire = convertChangeset(cs, t.text, 'points');
    expect(wire).toMatch(/^Z:4>1/); // four code points, one more after
    expect(convertChangeset(wire, t.text, 'units')).toBe(cs);
    // Replacing one emoji by another of the same first half stays whole.
    const swap = editChangeset({ text: '😀\n', attribs: '|1+3' }, '😁', 'a.me', d.pool)!;
    expect(swap.endsWith('$😁')).toBe(true);
  });

  it('typed text looks like its surroundings; formats toggle', () => {
    const deck = new Deck();
    deck.slides = [{ id: 's', notes: { text: 'abc\n', attribs: '|1+4' }, elements: [] }];
    const n = (): { text: string; attribs: string } => deck.slides[0].notes;
    const run = (changeset: string): void => deck.apply({ type: 'text', slide: 's', changeset });
    run(formatChangeset(n(), 0, 2, 'bold', true, deck.pool));
    expect([...formatsOfRange(n(), 0, 2, deck.pool)]).toEqual(['bold']);
    expect([...formatsOfRange(n(), 0, 3, deck.pool)]).toEqual([]);
    expect([...formatsForInsert(n(), 2, deck.pool)]).toEqual(['bold']);
    run(editChangeset(n(), 'abXc', 'a.me', deck.pool)!);
    expect([...formatsOfRange(n(), 0, 3, deck.pool)]).toEqual(['bold']);
    run(formatChangeset(n(), 0, 4, 'bold', false, deck.pool));
    expect([...formatsOfRange(n(), 0, 1, deck.pool)]).toEqual([]);
  });

  it('moveCaret keeps the caret on its character', () => {
    expect(moveCaret('abc', 'xabc', 2)).toBe(3);
    expect(moveCaret('abc', 'abcx', 2)).toBe(2);
    expect(moveCaret('abcdef', 'abXf', 4)).toBe(3);
  });

  it('runs read formatting and drop list markers', () => {
    const d = new Deck();
    const bold = d.pool.putAttrib(['bold', 'true']);
    const lmkr = d.pool.putAttrib(['lmkr', '1']);
    const t = { text: 'ab\n*c\n', attribs: `*${bold}+1+1|1+1*${lmkr}+1|1+2` };
    const lines = runs(t, d.pool);
    expect(lines).toHaveLength(2);
    expect(lines[0][0]).toMatchObject({ text: 'a', bold: true });
    expect(lines[1].map((r) => r.text).join('')).toBe('c');
  });

  it('withoutForeignAuthors keeps only my authorship', () => {
    const d = new Deck();
    const t0 = { text: 'x\n', attribs: '|1+2' };
    const cs = editChangeset(t0, 'xy', 'a.other', d.pool)!;
    const deck = new Deck();
    deck.pool = d.pool;
    deck.slides = [{ id: 's', notes: t0, elements: [] }];
    deck.apply({ type: 'text', slide: 's', changeset: cs });
    const clean = withoutForeignAuthors(deck.slides[0].notes, d.pool, 'a.me');
    expect(clean.attribs).not.toMatch(/\*/);
    expect(clean.text).toBe('xy\n');
  });

  // --- lists ---

  const listText = (d: Deck, lines: Array<[string, string]>): { text: string; attribs: string } => {
    let t = { text: '\n', attribs: '|1+1' };
    const deck = new Deck();
    deck.pool = d.pool;
    deck.slides = [{ id: 's', notes: t, elements: [] }];
    const run = (cs: string | null): void => {
      if (cs) deck.apply({ type: 'text', slide: 's', changeset: cs });
      t = deck.slides[0].notes;
    };
    run(editChangeset(t, lines.map((l) => l[1]).join('\n'), 'a.me', d.pool));
    lines.forEach(([list], i) => {
      const at = new Shown(t, d.pool).lines[i].start;
      run(listChangeset(t, at, at, () => list, 'a.me', d.pool));
    });
    return t;
  };

  it('maps places on screen past the markers of lists', () => {
    const d = new Deck();
    const t = listText(d, [['', 'ab'], ['bullet1', 'c'], ['bullet2', ''], ['', '*']]);
    expect(t.text).toBe('ab\n*c\n*\n*\n');
    const s = new Shown(t, d.pool);
    expect(s.text).toBe('ab\nc\n\n*');
    expect(s.lines.map((l) => l.list)).toEqual(['', 'bullet1', 'bullet2', '']);
    expect([0, 1, 2, 3, 4, 5, 6, 7].map((i) => s.toText(i))).toEqual([0, 1, 2, 4, 5, 7, 8, 9]);
    for (let i = 0; i <= s.text.length; i++) expect(s.toScreen(s.toText(i))).toBe(i);
  });

  it('keeps the marker of the line after deleted ones', () => {
    const d = new Deck();
    const s = new Shown(listText(d, [['', 'x'], ['bullet1', 'ab'], ['bullet2', 'cd']]), d.pool); // x\n*ab\n*cd
    expect(s.replaced(0, 2, '')).toEqual({ start: 0, end: 2 }); // the line x
    expect(s.replaced(2, 5, '')).toEqual({ start: 2, end: 6 }); // the item ab
    expect(s.replaced(1, 2, '')).toEqual({ start: 1, end: 3 }); // x and ab are joined
    expect(s.replaced(0, 2, 'y')).toEqual({ start: 0, end: 3 });
    expect(s.linesOf(3, 7).map((l) => l.list)).toEqual(['bullet1']);
    expect(s.linesOf(7, 7).map((l) => l.list)).toEqual(['bullet2']);
  });

  it('numbers lists by level', () => {
    expect(labels(['number1', 'number1', 'number2', 'number2', 'bullet3', 'number1', 'number2', '', 'number1', 'indent1', 'bullet1']))
      .toEqual(['1.', '2.', '1.', '2.', '•', '3.', '1.', '', '1.', '', '•']);
  });

  it('changes lists and breaks lines in them', () => {
    const d = new Deck();
    const t = listText(d, [['bullet2', 'one'], ['number1', 'two']]);
    const deck = new Deck();
    deck.pool = d.pool;
    deck.slides = [{ id: 's', notes: t, elements: [] }];
    const now = () => deck.slides[0].notes;
    const run = (cs: string | null): void => void (cs && deck.apply({ type: 'text', slide: 's', changeset: cs }));
    const md = (): string => plainText(now(), d.pool);
    expect(md()).toBe('  • one\n1. two');
    run(breakChangeset(now(), 2, 3, 'a.me', d.pool)); // over the n
    expect(md()).toBe('  • o\n  • e\n1. two');
    run(breakChangeset(now(), 1, 4, 'a.me', d.pool)); // over a break
    expect(md()).toBe('  • \n  • e\n1. two');
    run(formatChangeset(now(), 0, now().text.length - 1, 'bold', true, d.pool));
    expect(md()).toBe('  • \n  • e\n1. two');
    expect([...formatsOfRange(now(), 0, now().text.length - 1, d.pool)]).toEqual(['bold']);
    run(listChangeset(now(), 0, now().text.length, () => '', 'a.me', d.pool));
    expect(now().text).toBe('\ne\ntwo\n');
    expect(listChangeset(now(), 0, 5, (l) => l, 'a.me', d.pool)).toBeNull();
  });
});
