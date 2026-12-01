package slides

import "fmt"

// Document is the authoritative state of one deck: the deck, the log of the
// ops that built it, and the head revision. It is not safe for concurrent
// use; the caller serializes (sheetdoc does the same for sheets).
type Document struct {
	deck *Deck
	log  []Op // log[i] took the deck from revision i to i+1
}

// NewDocument starts a document at revision 0.
func NewDocument(d *Deck) *Document { return &Document{deck: d} }

// NewDocumentAt is a document whose deck already has log applied (loaded
// from a snapshot), so stale ops can still be rebased past log.
func NewDocumentAt(d *Deck, log []Op) *Document {
	return &Document{deck: d, log: append([]Op(nil), log...)}
}

func (doc *Document) Head() int   { return len(doc.log) }
func (doc *Document) Deck() *Deck { return doc.deck }
func (doc *Document) Log() []Op   { return doc.log }

// Submit rebases op from its base revision to the head, applies it and logs
// the rebased op. It returns the new head.
func (doc *Document) Submit(op Op) (int, error) {
	rev, _, err := doc.SubmitOnce(op)
	return rev, err
}

// SubmitOnce is Submit for ops a client may send twice (after a lost
// acknowledgement): an op whose Cid is already logged after its base
// revision is not applied again. duplicate reports that; rev is then the
// revision of the logged op.
func (doc *Document) SubmitOnce(op Op) (rev int, duplicate bool, err error) {
	if err = op.Validate(); err != nil {
		return 0, false, err
	}
	head := len(doc.log)
	if op.BaseRev < 0 || op.BaseRev > head {
		return 0, false, fmt.Errorf("submit: baseRev %d out of range (head %d)", op.BaseRev, head)
	}
	if op.Cid != "" {
		for i := op.BaseRev; i < head; i++ {
			if doc.log[i].Cid == op.Cid {
				return i + 1, true, nil
			}
		}
	}
	// The pool changes before the op is applied (rebasing text needs its
	// attributes in it); if the op fails, the pool goes back.
	pool := doc.deck.Pool.Clone()
	fail := func(err error) (int, bool, error) {
		doc.deck.Pool = pool
		return 0, false, err
	}
	op, err = doc.deck.Intern(op)
	if err != nil {
		return fail(err)
	}
	for _, applied := range doc.log[op.BaseRev:] {
		op = doc.deck.Transform(op, applied)
	}
	op.BaseRev = head
	op = doc.deck.Normalize(op)
	if err := doc.deck.Apply(op); err != nil {
		return fail(err)
	}
	doc.log = append(doc.log, op)
	return len(doc.log), false, nil
}

// Normalize marks an op that would change nothing as a noop: its target is
// gone, it adds what exists, or it deletes the last slide. Rebasing other ops
// past it then does nothing either.
func (d *Deck) Normalize(op Op) Op {
	if op.Noop {
		return op
	}
	s, _ := d.SlideByID(op.Slide)
	switch op.Type {
	case OpAddSlide:
		if s != nil {
			return noopOp(op)
		}
	case OpDeleteSlide:
		if s == nil || len(d.Slides) <= 1 {
			return noopOp(op)
		}
	case OpMoveSlide, OpSetSlide:
		if s == nil {
			return noopOp(op)
		}
	case OpAddElement:
		if s == nil {
			return noopOp(op)
		}
		if e, _ := s.ElementByID(op.Element); e != nil {
			return noopOp(op)
		}
	case OpDeleteElement, OpMoveElement, OpSetElement:
		if s == nil {
			return noopOp(op)
		}
		if e, _ := s.ElementByID(op.Element); e == nil {
			return noopOp(op)
		}
	case OpText:
		if d.textOf(op.Slide, op.Element) == nil {
			return noopOp(op)
		}
	}
	return op
}

// noopOp keeps an op's identity (type, target, cid) but drops its payload.
// The pool entries stay: they are in the deck's pool now, and replaying the
// log must add them too.
func noopOp(op Op) Op {
	return Op{Type: op.Type, BaseRev: op.BaseRev, Cid: op.Cid, Slide: op.Slide, Element: op.Element, Pool: op.Pool, Noop: true}
}
