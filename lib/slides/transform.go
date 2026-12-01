package slides

import "github.com/ether/etherpad-go/lib/changeset"

// Transform rebases in past applied, an op the server applied after in's
// base. Structural ops need nothing: they are ordered, properties are
// last-writer-wins and indexes are clamped when applied. Text needs the
// changeset algebra: two changesets on the same text are merged with
// Follow, as in pads.
func (d *Deck) Transform(in, applied Op) Op {
	if in.Noop || applied.Noop || in.Type != OpText {
		return in
	}
	switch applied.Type {
	case OpDeleteSlide:
		// Only deletes that removed their slide are logged as such (a
		// refused one, of the last slide, is a noop: Normalize).
		if applied.Slide == in.Slide {
			return noop(in)
		}
	case OpDeleteElement:
		if applied.Slide == in.Slide && applied.Element == in.Element && in.Element != "" {
			return noop(in)
		}
	case OpAddSlide, OpAddElement:
		// A slide or element added again after it was deleted (undo of a
		// delete) is a new text: in was composed against the old one, and
		// the delete before it already made in a noop.
	case OpText:
		if applied.Slide != in.Slide || applied.Element != in.Element {
			return in
		}
		cs, err := changeset.Follow(applied.Changeset, in.Changeset, false, &d.Pool)
		if err != nil {
			// The changesets do not fit together: in was composed against
			// a text that never was. Drop it rather than corrupt the text.
			return noop(in)
		}
		in.Changeset = *cs
	}
	return in
}

func noop(op Op) Op { return noopOp(op) }
