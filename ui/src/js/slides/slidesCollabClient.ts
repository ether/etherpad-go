// SlidesCollabClient keeps a deck in step with the server, like the sheet's
// SheetCollabClient: `server` replays the confirmed op log, `display` is that
// plus the ops this client has not had confirmed. One op is in flight at a
// time; remote ops arrive already rebased by the server, and the pending ops
// are rebased past them here the way the server rebases (transform below),
// so `server` stays a faithful copy and every client converges.
import { compose, follow } from '../Changeset';
import { Deck, cloneElement, cloneSlide, internOp, withPool, type Op } from './model';
import { convertChangeset, convertText } from './text';
import { invertOp } from './undo';

export interface SlidesTransport {
  send(op: Op): void;
}

// transform rebases a pending op past a remote one (lib/slides/transform.go):
// structure needs nothing (ordered, last writer wins, indexes clamped); a
// text op loses its target with its slide or element, and two text ops on
// the same text merge with follow.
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
      if (applied.slide !== op.slide || (applied.element ?? '') !== (op.element ?? '')) return op;
      try {
        return { ...op, changeset: follow(applied.changeset!, op.changeset!, false, deck.pool) };
      } catch {
        return { ...op, noop: true };
      }
    default:
      return op;
  }
}

// convertOp converts the text lengths of an op between this client's (UTF-16
// units) and the server's (code points); deck is the state the op applies to.
export function convertOp(op: Op, deck: Deck, to: 'points' | 'units'): Op {
  const out = { ...op };
  if (op.changeset) {
    const t = deck.textOf(op.slide, op.element);
    if (t) out.changeset = convertChangeset(op.changeset, t.text, to);
  }
  if (op.slideData) {
    out.slideData = cloneSlide(op.slideData);
    out.slideData.notes = convertText(out.slideData.notes, to);
    for (const e of out.slideData.elements) if (e.text) e.text = convertText(e.text, to);
  }
  if (op.elementData?.text) {
    out.elementData = cloneElement(op.elementData);
    out.elementData.text = convertText(op.elementData.text, to);
  }
  return out;
}

const sameText = (a: Op, b: Op): boolean =>
  a.type === 'text' && b.type === 'text' && a.slide === b.slide && (a.element ?? '') === (b.element ?? '');

const RESEND_MS = 10_000; // an op without an answer goes out again after this
const TYPING_MS = 1000; // keystrokes closer together are undone together
const MAX_HISTORY = 200;

export class SlidesCollabClient {
  rev: number;
  epoch: number;
  display: Deck;
  onChange: (remote: boolean) => void = () => {};

  private server: Deck;
  private pending: Op[] = [];
  private committing = false;
  private connected = true;
  private readonly clientId = newClientId();
  private seq = 0;
  private resendTimer: ReturnType<typeof setTimeout> | null = null;
  // Undo entries hold the ops that undo a step, in the order to apply them;
  // the last entry applies to the deck as displayed.
  private undoStack: Op[][] = [];
  private redoStack: Op[][] = [];
  private group: Op[] | null = null;
  private mode: 'edit' | 'undo' | 'redo' = 'edit';
  private lastTyped = 0;

  constructor(deck: Deck, head: number, epoch: number, private transport: SlidesTransport, private me = '') {
    this.server = deck;
    this.rev = head;
    this.epoch = epoch;
    // One pool for both copies: an attribute keeps its number everywhere.
    this.display = deck.clone();
    this.display.pool = deck.pool;
  }

  hasPending(): boolean {
    return this.pending.length > 0;
  }

  disconnected(): void {
    this.connected = false;
    this.stopTimer();
  }

  // unconfirmed hands over the edits the server has not confirmed, with the
  // attributes they use, for requeue on another client.
  unconfirmed(): Op[] {
    return this.pending.filter((p) => !p.noop).map((p) => withPool(p, this.server.pool));
  }

  // requeue takes over the edits of a client whose deck could not be caught
  // up (the server started it over). Best effort: an edit whose place is
  // gone is left out. It returns how many were.
  requeue(ops: Op[]): number {
    let lost = 0;
    for (const old of ops) {
      const { cid: _cid, baseRev: _rev, ...op } = internOp(old, this.server.pool);
      try {
        if (!invertOp(this.display, op, this.me)) throw new Error('target gone');
        this.display.apply(op);
        this.pending.push(op);
      } catch {
        lost++;
      }
    }
    this.rebuild();
    this.onChange(true);
    this.flush();
    return lost;
  }

  // resume follows SLIDES_CAUGHT_UP: an op still in flight was not stored
  // and goes out again with its cid.
  resume(): void {
    this.connected = true;
    this.committing = false;
    this.flush();
  }

  // applyLocal applies an edit at once and queues it. Typing makes one text
  // op per keystroke; one waiting behind the op in flight and touching the
  // same text absorbs the next, so a burst of typing goes out as one op.
  applyLocal(op: Op): void {
    const inverse = invertOp(this.display, op, this.me);
    if (!inverse) return; // changes nothing: its target is gone
    this.display.apply(op);
    this.record(inverse);
    // An op that was sent (it has a cid) must stay as it was sent.
    const last = this.pending[this.pending.length - 1];
    if (last && last.cid === undefined && !last.noop && sameText(last, op)) {
      this.pending[this.pending.length - 1] = { ...last, changeset: compose(last.changeset!, op.changeset!, this.server.pool) };
    } else {
      this.pending.push(op);
    }
    this.onChange(false);
    this.flush();
  }

  // --- history ---------------------------------------------------------------

  canUndo(): boolean {
    return this.undoStack.length > 0;
  }

  canRedo(): boolean {
    return this.redoStack.length > 0;
  }

  // undo and redo send a recorded entry as ordinary edits, so they merge with
  // what others did since. They return the ops applied.
  undo(): Op[] {
    this.closeGroup();
    return this.replay(this.undoStack.pop(), 'undo');
  }

  redo(): Op[] {
    this.closeGroup();
    return this.replay(this.redoStack.pop(), 'redo');
  }

  private replay(entry: Op[] | undefined, mode: 'undo' | 'redo'): Op[] {
    if (!entry) return [];
    this.mode = mode;
    for (const op of entry) {
      try {
        this.applyLocal({ ...op });
      } catch (err) {
        console.warn('slides: a step can no longer be undone', err);
      }
    }
    this.closeGroup();
    this.mode = 'edit';
    return entry;
  }

  // record collects the inverses of one tick into one entry, last op first.
  private record(inverse: Op): void {
    if (this.group === null) {
      this.group = [];
      queueMicrotask(() => this.closeGroup());
    }
    this.group.unshift(inverse);
  }

  private closeGroup(): void {
    const entry = this.group;
    this.group = null;
    if (!entry) return;
    if (this.mode === 'undo') {
      this.redoStack.push(entry);
      return;
    }
    const now = Date.now();
    const typing = this.mode === 'edit' && entry.length === 1 && entry[0].type === 'text';
    const last = this.undoStack[this.undoStack.length - 1];
    if (typing && last && now - this.lastTyped < TYPING_MS && last.every((o) => sameText(o, entry[0]))) last.unshift(entry[0]);
    else this.undoStack.push(entry);
    this.lastTyped = typing ? now : 0;
    if (this.undoStack.length > MAX_HISTORY) this.undoStack.shift();
    if (this.mode === 'edit') this.redoStack = [];
  }

  // rebaseHistory moves a stack past a remote op (as the display sees it).
  private rebaseHistory(stack: Op[][], remote: Op): Op[][] {
    let applied = remote;
    const out: Op[][] = [];
    for (let i = stack.length - 1; i >= 0; i--) {
      const entry = stack[i].map((op) => {
        const next = transform(op, applied, this.server);
        applied = rebasePast(applied, op, this.server);
        return next;
      });
      const live = entry.filter((op) => !op.noop);
      if (live.length > 0) out.unshift(live);
    }
    return out;
  }

  // --- wire --------------------------------------------------------------------

  private stopTimer(): void {
    if (this.resendTimer) clearTimeout(this.resendTimer);
    this.resendTimer = null;
  }

  private flush(): void {
    if (!this.connected || this.committing || this.pending.length === 0) return;
    this.committing = true;
    const head = this.pending[0];
    this.pending[0] = { ...head, cid: head.cid ?? `${this.clientId}:${++this.seq}` };
    this.sendHead();
  }

  // sendHead sends the first pending op, and again when no answer comes (the
  // server could not store it just then). The cid lets the server store it
  // only once.
  private sendHead(): void {
    this.stopTimer();
    const op: Op = { ...this.pending[0], baseRev: this.rev };
    this.pending[0] = op;
    this.transport.send(withPool(convertOp(op, this.server, 'points'), this.server.pool));
    this.resendTimer = setTimeout(() => {
      if (this.connected && this.committing && this.pending.length > 0) this.sendHead();
    }, RESEND_MS);
  }

  onAccept(newRev: number, cid?: string): void {
    if (!this.committing || this.pending.length === 0) return;
    if (cid !== undefined && cid !== this.pending[0].cid) return;
    if (newRev <= this.rev) return;
    this.stopTimer();
    const confirmed = this.pending.shift() as Op;
    this.server.apply(confirmed);
    this.rev = newRev;
    this.committing = false;
    this.rebuild();
    this.onChange(false);
    this.flush();
  }

  onReject(cid?: string): void {
    if (!this.committing || this.pending.length === 0) return;
    if (cid !== undefined && cid !== this.pending[0].cid) return;
    this.stopTimer();
    this.pending.shift();
    this.committing = false;
    // The history counts on the refused edit.
    this.undoStack = [];
    this.redoStack = [];
    this.rebuild();
    this.onChange(true);
    this.flush();
  }

  // onRemote applies an op the server stored (in the deck's numbering).
  onRemote(wireOp: Op, newRev: number): void {
    if (newRev <= this.rev) return;
    if (this.committing && wireOp.cid !== undefined && wireOp.cid === this.pending[0]?.cid) {
      this.onAccept(newRev, wireOp.cid);
      return;
    }
    const op = convertOp(internOp(wireOp, this.server.pool), this.server, 'units');
    this.server.apply(op);
    this.rev = newRev;
    // The in-flight op is rebased like the server rebases it; the queued
    // ones follow it, in order.
    let applied = op;
    this.pending = this.pending.map((p) => {
      const next = transform(p, applied, this.server);
      // A queued op composed after p sees p applied: rebase the remote op
      // past p for the ops behind it.
      applied = rebasePast(applied, p, this.server);
      return next;
    });
    // applied is now the remote op as the display sees it.
    this.closeGroup();
    this.undoStack = this.rebaseHistory(this.undoStack, applied);
    this.redoStack = this.rebaseHistory(this.redoStack, applied);
    this.pending = this.pending.filter((p, i) => !p.noop || (i === 0 && this.committing));
    this.rebuild();
    this.onChange(true);
  }

  private rebuild(): void {
    const d = this.server.clone();
    d.pool = this.server.pool;
    this.pending = this.pending.filter((p) => {
      try {
        d.apply(p);
        return true;
      } catch (err) {
        // Only after a refused edit: this one was made on top of it.
        console.warn('slides: an edit no longer fits', err);
        return p.cid !== undefined;
      }
    });
    this.display = d;
  }
}

// rebasePast moves a remote op past a pending one, for the ops queued after
// it: a remote text change follows a pending one of the same text (with the
// opposite tie-break) and ends where the pending op deletes its target.
function rebasePast(remote: Op, pending: Op, deck: Deck): Op {
  if (remote.noop || pending.noop) return remote;
  // Nothing is left of a box (or its slide) that the pending op deletes, so
  // the remote op does nothing to what is queued behind it.
  const gone =
    remote.slide === pending.slide &&
    (pending.type === 'deleteSlide' || (pending.type === 'deleteElement' && remote.element === pending.element && !!remote.element));
  if (gone) return { ...remote, noop: true };
  if (remote.type !== 'text') return remote;
  if (!sameText(remote, pending)) return remote;
  try {
    return { ...remote, changeset: follow(pending.changeset!, remote.changeset!, true, deck.pool) };
  } catch {
    return { ...remote, noop: true };
  }
}

function newClientId(): string {
  const bytes = new Uint8Array(8);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}
