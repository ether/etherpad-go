// Moving this client's edits past someone else's, the way the server orders
// them (lib/slides/transform.go).
import { follow } from '../Changeset';
import { Deck, cloneSlide, type Op } from './model';
import { withoutForeignAuthors } from './text';

export const sameText = (a: Op, b: Op): boolean =>
  a.type === 'text' && b.type === 'text' && a.slide === b.slide && (a.element ?? '') === (b.element ?? '');

// transform rebases a pending op past a remote one: structure needs nothing
// (ordered, last writer wins, indexes clamped); a text op loses its target
// with its slide or element, and two text ops on the same text merge with
// follow.
export function transform(op: Op, applied: Op, deck: Deck): Op {
  if (op.noop || applied.noop || op.type !== 'text') return op;
  switch (applied.type) {
    case 'deleteSlide':
      return applied.slide === op.slide ? { ...op, noop: true } : op;
    case 'deleteElement':
      return op.element && applied.slide === op.slide && applied.element === op.element ? { ...op, noop: true } : op;
    // Someone brought the box (or slide) back while this client did too:
    // theirs was first and has another text than the one op was made for.
    case 'addSlide':
      return applied.slide === op.slide ? { ...op, noop: true } : op;
    case 'addElement':
      return applied.slide === op.slide && applied.element === op.element ? { ...op, noop: true } : op;
    case 'text':
      if (!sameText(applied, op)) return op;
      try {
        return { ...op, changeset: follow(applied.changeset!, op.changeset!, false, deck.pool) };
      } catch {
        return { ...op, noop: true };
      }
    default:
      return op;
  }
}

// --- properties -----------------------------------------------------------------

type Props = Record<string, unknown>;

// propsOf lists the properties a setElement, setSlide or setDeck op sets; the
// theme's are separate ones, like on the server.
function propsOf(op: Op): Props | null {
  switch (op.type) {
    case 'setElement':
      return { ...op.props };
    case 'setSlide':
      return { ...op.slideProps };
    case 'setDeck': {
      const { theme, ...rest } = op.deck ?? {};
      const out: Props = { ...rest };
      for (const [k, v] of Object.entries(theme ?? {})) out[`theme.${k}`] = v;
      return out;
    }
    default:
      return null;
  }
}

function withProps(op: Op, p: Props): Op {
  if (Object.keys(p).length === 0) return { ...op, noop: true };
  if (op.type === 'setElement') return { ...op, props: p as Op['props'] };
  if (op.type === 'setSlide') return { ...op, slideProps: p as Op['slideProps'] };
  const theme: Props = {};
  const deck: Props = {};
  for (const [k, v] of Object.entries(p)) {
    if (k.startsWith('theme.')) theme[k.slice(6)] = v;
    else deck[k] = v;
  }
  if (Object.keys(theme).length > 0) deck.theme = theme;
  return { ...op, deck: deck as Op['deck'] };
}

const sameThing = (a: Op, b: Op): boolean => a.type === b.type && a.slide === b.slide && a.element === b.element;

const split = (p: Props, keys: Props): [Props, Props] => {
  const shared: Props = {};
  const rest: Props = {};
  for (const [k, v] of Object.entries(p)) (k in keys ? shared : rest)[k] = v;
  return [shared, rest];
};

// RemotePass carries one remote op past this client's pending edits, oldest
// first, and then back down its undo history, newest first. `applied` is the
// remote op as the edit at hand sees it. What a pending edit covers up - a
// property it sets again, a box it deletes - is put aside in `hidden`: the
// undo step that uncovers it must bring back the other person's version, not
// the one from before.
export class RemotePass {
  private hidden: Array<{ op: Op; by: 'slide' | 'element' | 'props' }> = [];

  // `undo` is the op that would undo the remote one on the server's deck.
  constructor(public applied: Op, private undo: Op | null, private deck: Deck, private me: string) {}

  // pending rebases one unconfirmed edit.
  pending(op: Op): Op {
    const out = op.cid === undefined ? this.restore(op) : op;
    const next = out === op ? transform(op, this.applied, this.deck) : out;
    if (out === op) this.past(op);
    return next;
  }

  // history rebases one undo step (or, on a copy without hidden, redo step).
  history(op: Op): Op {
    const restored = this.restore(op);
    if (restored !== op) return restored;
    let next = transform(op, this.applied, this.deck);
    const theirs = this.applied.noop ? null : propsOf(this.applied);
    const mine = propsOf(op);
    // Someone set the same property since: their value stays.
    if (theirs && mine && !op.noop && sameThing(op, this.applied)) next = withProps(op, split(mine, theirs)[1]);
    const below = propsOf(op) ? this.uncover(op, next) : null;
    if (below) return below;
    // A property that stays theirs is not covered up by this step.
    this.past(theirs && mine ? next : op);
    return next;
  }

  // forRedo is the pass as the redo history sees it: from the displayed deck.
  forRedo(): RemotePass {
    return new RemotePass(this.applied, this.undo, this.deck, this.me);
  }

  // uncover: an undo step that sets a property back to the value this
  // client's edit had covered up.
  private uncover(op: Op, now: Op): Op | null {
    const last = this.hidden[this.hidden.length - 1];
    if (last?.by !== 'props' || now.noop || !sameThing(op, last.op)) return null;
    const top = last.op;
    // The step is the one if it goes back to what the property was before the
    // remote op; steps between several edits of this client's do not.
    const mine = propsOf(now)!;
    const was = (this.undo && propsOf(this.undo)) ?? {};
    const back = Object.fromEntries(Object.entries(mine).filter(([k, v]) => k in was && was[k] === v));
    const [shared, rest] = split(propsOf(top)!, back);
    if (Object.keys(shared).length === 0) return null;
    this.hidden.pop();
    if (Object.keys(rest).length > 0) this.hidden.push({ op: withProps(top, rest), by: 'props' });
    // For the steps before this one, the other person's edit is in view.
    const seen = this.applied.noop || !sameThing(this.applied, top) ? {} : propsOf(this.applied)!;
    this.applied = withProps({ ...top, noop: undefined }, { ...seen, ...shared });
    return withProps(now, { ...mine, ...shared });
  }

  // restore: an op that brings back a box or slide which was deleted before
  // the remote edit of it was seen gets that edit put in.
  private restore(op: Op): Op {
    const last = this.hidden[this.hidden.length - 1];
    if (!last || op.noop || op.slide !== last.op.slide) return op;
    const top = last.op;
    if (!(op.type === 'addSlide' && last.by === 'slide') && !(op.type === 'addElement' && last.by === 'element' && op.element === top.element)) return op;
    const d = new Deck();
    d.pool = this.deck.pool;
    d.slides = [
      op.slideData ? cloneSlide(op.slideData) : { id: op.slide!, notes: { text: '\n', attribs: '|1+1' }, elements: [op.elementData!] },
    ];
    try {
      d.apply(top);
    } catch {
      return op;
    }
    this.hidden.pop();
    this.applied = top;
    const [s] = d.slides;
    // The server takes text back only under this client's name (or none).
    s.notes = withoutForeignAuthors(s.notes, d.pool, this.me);
    for (const e of s.elements) if (e.text) e.text = withoutForeignAuthors(e.text, d.pool, this.me);
    return op.type === 'addSlide' ? { ...op, slideData: s } : { ...op, elementData: s.elements[0] };
  }

  // past moves the remote op past op, for the edits next in line.
  private past(op: Op): void {
    const remote = this.applied;
    if (remote.noop || op.noop) return;
    const slideGone = op.type === 'deleteSlide' && remote.slide === op.slide;
    const elementGone =
      op.type === 'deleteElement' && remote.slide === op.slide && remote.element === op.element && !!remote.element;
    if (slideGone || elementGone) {
      // What they changed about it comes back with it; that they deleted it
      // too, or brought it back themselves, does not matter to an undo.
      const about = slideGone ? !['addSlide', 'deleteSlide', 'moveSlide'].includes(remote.type) : ['text', 'setElement'].includes(remote.type);
      if (about) this.hidden.push({ op: remote, by: slideGone ? 'slide' : 'element' });
      this.applied = { ...remote, noop: true };
      return;
    }
    if (sameText(remote, op)) {
      try {
        this.applied = { ...remote, changeset: follow(op.changeset!, remote.changeset!, true, this.deck.pool) };
      } catch {
        this.applied = { ...remote, noop: true };
      }
      return;
    }
    const theirs = propsOf(remote);
    const mine = propsOf(op);
    if (theirs && mine && sameThing(remote, op)) {
      const [covered, rest] = split(theirs, mine);
      if (Object.keys(covered).length === 0) return;
      this.hidden.push({ op: withProps(remote, covered), by: 'props' });
      this.applied = withProps(remote, rest);
    }
  }
}
