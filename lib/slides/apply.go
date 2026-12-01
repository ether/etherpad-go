package slides

import (
	"fmt"
	"slices"

	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/utils"
)

// Apply changes the deck by op, which is already rebased to the deck's
// revision (Document.Submit). An op whose target is gone does nothing: the
// ops are ordered, so the one that removed it simply came first.
func (d *Deck) Apply(op Op) error {
	if err := op.Validate(); err != nil {
		return err
	}
	if err := d.ensurePool(op.Pool); err != nil {
		return err
	}
	if op.Noop {
		return nil
	}
	switch op.Type {
	case OpSetDeck:
		p := op.Deck
		if p.Title != nil {
			d.Title = *p.Title
		}
		if p.Width != nil {
			d.Width = *p.Width
		}
		if p.Height != nil {
			d.Height = *p.Height
		}
		if p.Theme != nil {
			p.Theme.apply(&d.Theme)
		}
		return nil

	case OpAddSlide:
		if s, _ := d.SlideByID(op.Slide); s != nil {
			return nil // concurrent duplicate add: the first wins
		}
		if len(d.Slides) >= MaxSlides {
			return fmt.Errorf("addSlide: at most %d slides", MaxSlides)
		}
		if err := d.checkTexts(op.SlideData); err != nil {
			return err
		}
		d.Slides = slices.Insert(d.Slides, min(op.Index, len(d.Slides)), op.SlideData.Clone())
		return nil

	case OpDeleteSlide:
		if _, i := d.SlideByID(op.Slide); i >= 0 && len(d.Slides) > 1 {
			// The last slide stays: a deck always has one.
			d.Slides = slices.Delete(d.Slides, i, i+1)
		}
		return nil

	case OpMoveSlide:
		s, i := d.SlideByID(op.Slide)
		if s == nil {
			return nil
		}
		rest := slices.Delete(slices.Clone(d.Slides), i, i+1)
		d.Slides = slices.Insert(rest, min(op.Index, len(rest)), s)
		return nil

	case OpSetSlide:
		s, _ := d.SlideByID(op.Slide)
		if s == nil {
			return nil
		}
		p := op.SlideProps
		if p.Layout != nil {
			s.Layout = *p.Layout
		}
		if p.Background != nil {
			s.Background = *p.Background
		}
		if p.Hidden != nil {
			s.Hidden = *p.Hidden
		}
		return nil
	}

	// Element and text ops need their slide.
	s, _ := d.SlideByID(op.Slide)
	if s == nil {
		return nil
	}
	switch op.Type {
	case OpAddElement:
		if e, _ := s.ElementByID(op.Element); e != nil {
			return nil // duplicate add: the first wins
		}
		if len(s.Elements) >= MaxElements {
			return fmt.Errorf("addElement: at most %d elements on a slide", MaxElements)
		}
		e := op.ElementData.Clone()
		if e.Text != nil {
			if err := d.checkPoolRefs(e.Text.Attribs); err != nil {
				return err
			}
		}
		s.Elements = slices.Insert(s.Elements, min(op.Index, len(s.Elements)), e)
		return nil

	case OpDeleteElement:
		if _, i := s.ElementByID(op.Element); i >= 0 {
			s.Elements = slices.Delete(s.Elements, i, i+1)
		}
		return nil

	case OpMoveElement:
		e, i := s.ElementByID(op.Element)
		if e == nil {
			return nil
		}
		rest := slices.Delete(slices.Clone(s.Elements), i, i+1)
		s.Elements = slices.Insert(rest, min(op.Index, len(rest)), e)
		return nil

	case OpSetElement:
		e, i := s.ElementByID(op.Element)
		if e == nil {
			return nil
		}
		next := op.Props.patched(e)
		if err := next.Validate(); err != nil {
			return fmt.Errorf("setElement: %w", err)
		}
		s.Elements[i] = next
		return nil

	case OpText:
		t := d.textOf(op.Slide, op.Element)
		if t == nil {
			return nil
		}
		if err := d.checkPoolRefs(op.Changeset); err != nil {
			return err
		}
		next, err := changeset.ApplyToAText(op.Changeset, *t, d.Pool)
		if err != nil {
			return fmt.Errorf("text: %w", err)
		}
		if err := checkAText(*next); err != nil {
			return fmt.Errorf("text: %w", err)
		}
		*t = *next
		return nil
	}
	return fmt.Errorf("unknown op type %q", op.Type)
}

// checkTexts checks that the texts of a new slide only use attributes of the
// deck's pool.
func (d *Deck) checkTexts(s *Slide) error {
	if err := d.checkPoolRefs(s.Notes.Attribs); err != nil {
		return err
	}
	for _, e := range s.Elements {
		if e.Text != nil {
			if err := d.checkPoolRefs(e.Text.Attribs); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkPoolRefs checks that every attribute number in ops (an attribution or
// a changeset) is in the deck's pool.
func (d *Deck) checkPoolRefs(s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] == '$' {
			return nil // the char bank follows
		}
		if s[i] != '*' {
			continue
		}
		j := i + 1
		for j < len(s) && isBase36(s[j]) {
			j++
		}
		n, err := utils.ParseNum(s[i+1 : j])
		if err != nil {
			return fmt.Errorf("attribute %q invalid", s[i+1:j])
		}
		if _, ok := d.Pool.NumToAttrib[n]; !ok {
			return fmt.Errorf("attribute %d not in the pool", n)
		}
		i = j - 1
	}
	return nil
}

func isBase36(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' }
