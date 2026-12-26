package slidesfmt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/ether/etherpad-go/lib/slides"
)

// merger turns the changes someone made in a folder into ops. The folder was
// written from base; others may have changed the presentation since. Only
// what differs between base and the folder is a change, and it is made on
// top of the others' changes. Nothing is lost on the way:
//   - texts are merged like in the editor,
//   - what was deleted here but changed there meanwhile stays,
//   - what was deleted there but changed here comes back,
//   - a property changed on both sides gets the folder's value.
//
// The last three are reported.
type merger struct {
	doc     *slides.Document
	baseRev int
	base    *slides.Deck
	author  string
	push    string // names this push; its ops' cids start with it
	ops     []slides.Op
	notes   []string
}

// Merge returns the ops that bring the changes of folder into doc, and what
// the person should know about them. doc, a copy of the current document, is
// changed on the way. push names the attempt: a repeated one with the same
// name does not do again what is done.
func Merge(doc *slides.Document, base *slides.Deck, baseRev int, folder *Deck, author, push string) ([]slides.Op, []string, error) {
	m := &merger{doc: doc, base: base, baseRev: baseRev, author: author, push: push}
	if err := m.run(folder); err != nil {
		return nil, nil, err
	}
	return m.ops, m.notes, nil
}

// PushID names a push by what it brings.
func PushID(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func (m *merger) note(format string, args ...any) {
	m.notes = append(m.notes, fmt.Sprintf(format, args...))
}

func (m *merger) cid(op slides.Op) string {
	return m.push + ":" + PushID(string(op.Type), op.Slide, op.Element)
}

// done reports whether an earlier attempt of this push stored the op.
func (m *merger) done(cid string) bool {
	return slices.ContainsFunc(m.doc.Log()[m.baseRev:], func(o slides.Op) bool { return o.Cid == cid })
}

// submit makes one change and reports whether it reached its target.
func (m *merger) submit(op slides.Op) (bool, error) {
	if op.Cid == "" {
		op.Cid = m.cid(op)
	}
	if m.done(op.Cid) {
		return true, nil
	}
	op.BaseRev = m.baseRev
	if _, err := m.doc.Submit(op); err != nil {
		return false, err
	}
	m.ops = append(m.ops, op)
	return !m.doc.Log()[m.doc.Head()-1].Noop, nil
}

// touched reports whether others changed a slide (or an element of it) since
// base; only moving it is no reason to keep it.
func (m *merger) touched(slide, element string) bool {
	return slices.ContainsFunc(m.doc.Log()[m.baseRev:], func(o slides.Op) bool {
		return !o.Noop && o.Type != slides.OpMoveSlide && o.Type != slides.OpMoveElement && !strings.HasPrefix(o.Cid, m.push+":") && o.Slide == slide && (element == "" || o.Element == element)
	})
}

func (m *merger) deck() *slides.Deck { return m.doc.Deck() }

func (m *merger) run(f *Deck) error {
	base, err := FromDeck(m.base)
	if err != nil {
		return err
	}
	if err := m.deckProps(base, f); err != nil {
		return err
	}
	old := map[string]*Slide{}
	for _, s := range base.Slides {
		old[s.ID] = s
	}

	order := make([]string, 0, len(f.Slides)) // under the ids they have now
	moved := movedIDs(ids(base.Slides, slideID), ids(f.Slides, slideID))
	for i, s := range f.Slides {
		now, _ := m.deck().SlideByID(s.ID)
		was := old[s.ID]
		id := s.ID
		op := slides.Op{Type: slides.OpAddSlide, Slide: s.ID}
		op.Cid = m.cid(op)
		switch {
		case m.done(op.Cid):
			// Added by an earlier attempt, maybe under another id.
			for _, o := range m.doc.Log()[m.baseRev:] {
				if o.Cid == op.Cid {
					id = o.Slide
				}
			}
		case was != nil && now != nil:
			if err := m.slide(was, s); err != nil {
				return err
			}
			if moved[s.ID] {
				if err := m.move(slides.Op{Type: slides.OpMoveSlide, Slide: s.ID}, ids(m.deck().Slides, deckSlideID), s.ID, order); err != nil {
					return err
				}
			}
		case was != nil && equalSlides(was, s):
			continue // deleted there, not touched here
		default:
			if was != nil {
				m.note("slide %s was deleted meanwhile, but you changed it: it is back", s.ID)
				s = filled(s, was)
			} else if now != nil {
				id = free(s.ID, func(id string) bool { x, _ := m.deck().SlideByID(id); return x == nil })
				m.note("slide %s was added on both sides: yours is now %s", s.ID, id)
			}
			op.Slide, op.Index = id, after(ids(m.deck().Slides, deckSlideID), order)
			pool := newWirePool()
			if op.SlideData, err = s.build(id, m.author, pool); err != nil {
				return fmt.Errorf("slide %s: %w", s.ID, err)
			}
			op.Pool = pool.entries()
			if _, err := m.submit(op); err != nil {
				return fmt.Errorf("slide %d: %w", i+1, err)
			}
		}
		order = append(order, id)
	}

	keep := ids(f.Slides, slideID)
	for _, s := range base.Slides {
		if slices.Contains(keep, s.ID) {
			continue
		}
		if now, _ := m.deck().SlideByID(s.ID); now == nil {
			continue
		}
		if m.touched(s.ID, "") {
			m.note("slide %s was changed meanwhile: it is not deleted", s.ID)
			continue
		}
		if _, err := m.submit(slides.Op{Type: slides.OpDeleteSlide, Slide: s.ID}); err != nil {
			return err
		}
	}
	return nil
}

func ids[T any](list []T, id func(T) string) []string {
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = id(x)
	}
	return out
}

func slideID(s *Slide) string             { return s.ID }
func elementID(e *Element) string         { return e.Id }
func deckSlideID(s *slides.Slide) string  { return s.Id }
func deckElemID(e *slides.Element) string { return e.Id }

func free(id string, ok func(string) bool) string {
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("-%d", i)
		if next := id[:min(len(id), 64-len(suffix))] + suffix; ok(next) {
			return next
		}
	}
}

// after is the place behind the last of before that is in list.
func after(list, before []string) int {
	for i := len(before) - 1; i >= 0; i-- {
		if k := slices.Index(list, before[i]); k >= 0 {
			return k + 1
		}
	}
	return 0
}

// move puts id behind its predecessors.
func (m *merger) move(op slides.Op, list []string, id string, before []string) error {
	rest := slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == id })
	op.Index = after(rest, before)
	if slices.Index(list, id) == op.Index {
		return nil
	}
	_, err := m.submit(op)
	return err
}

// movedIDs are the ids that have to move to get from one order to another:
// all but a longest run that is in order.
func movedIDs(from, to []string) map[string]bool {
	at := map[string]int{}
	for i, id := range from {
		at[id] = i
	}
	var kept []string
	for _, id := range to {
		if _, ok := at[id]; ok {
			kept = append(kept, id)
		}
	}
	best, prev := make([]int, len(kept)), make([]int, len(kept))
	end := -1
	for i := range kept {
		best[i], prev[i] = 1, -1
		for j := range i {
			if at[kept[j]] < at[kept[i]] && best[j]+1 > best[i] {
				best[i], prev[i] = best[j]+1, j
			}
		}
		if end < 0 || best[i] > best[end] {
			end = i
		}
	}
	out := map[string]bool{}
	for _, id := range kept {
		out[id] = true
	}
	for ; end >= 0; end = prev[end] {
		delete(out, kept[end])
	}
	return out
}

// change compares a property: nil when the folder leaves it or it has the
// value already.
func change[T comparable](m *merger, where, name string, was, want, now T) *T {
	if want == was || want == now {
		return nil
	}
	if now != was {
		m.note("%s: %s was changed on both sides: yours counts (%v, not %v)", where, name, want, now)
	}
	return &want
}

func (m *merger) deckProps(was, want *Deck) error {
	now := m.deck()
	const where = DeckFile
	p := slides.DeckPatch{
		Title:  change(m, where, "title", was.Title, want.Title, now.Title),
		Width:  change(m, where, "width", was.Width, want.Width, now.Width),
		Height: change(m, where, "height", was.Height, want.Height, now.Height),
	}
	t := slides.ThemePatch{
		Background: change(m, where, "background", was.Theme.Background, want.Theme.Background, now.Theme.Background),
		TextColor:  change(m, where, "textColor", was.Theme.TextColor, want.Theme.TextColor, now.Theme.TextColor),
		Accent:     change(m, where, "accent", was.Theme.Accent, want.Theme.Accent, now.Theme.Accent),
		Font:       change(m, where, "font", was.Theme.Font, want.Theme.Font, now.Theme.Font),
	}
	if t != (slides.ThemePatch{}) {
		p.Theme = &t
	}
	if p == (slides.DeckPatch{}) {
		return nil
	}
	_, err := m.submit(slides.Op{Type: slides.OpSetDeck, Deck: &p})
	return err
}

func (m *merger) slide(was, want *Slide) error {
	now, _ := m.deck().SlideByID(want.ID)
	where := "slide " + want.ID
	p := slides.SlidePatch{
		Layout:     change(m, where, "layout", was.Layout, want.Layout, now.Layout),
		Background: change(m, where, "background", was.Background, want.Background, now.Background),
		Hidden:     change(m, where, "hidden", was.Hidden, want.Hidden, now.Hidden),
	}
	if p != (slides.SlidePatch{}) {
		if _, err := m.submit(slides.Op{Type: slides.OpSetSlide, Slide: want.ID, SlideProps: &p}); err != nil {
			return err
		}
	}
	if err := m.text(want.ID, "", was.Notes, want.Notes); err != nil {
		return fmt.Errorf("%s: notes: %w", where, err)
	}

	old := map[string]*Element{}
	for _, e := range was.Elements {
		old[e.Id] = e
	}
	order := make([]string, 0, len(want.Elements))
	moved := movedIDs(ids(was.Elements, elementID), ids(want.Elements, elementID))
	for _, e := range want.Elements {
		now, _ := m.deck().SlideByID(want.ID)
		cur, _ := now.ElementByID(e.Id)
		prev := old[e.Id]
		id := e.Id
		op := slides.Op{Type: slides.OpAddElement, Slide: want.ID, Element: e.Id}
		op.Cid = m.cid(op)
		if m.done(op.Cid) {
			for _, o := range m.doc.Log()[m.baseRev:] {
				if o.Cid == op.Cid {
					id = o.Element
				}
			}
			order = append(order, id)
			continue
		}
		if prev != nil && cur != nil && cur.Type != prev.Type {
			// Others made it another kind of element meanwhile.
			if equalElements(prev, e) {
				order = append(order, id)
				continue
			}
			e = filledElement(e, prev)
		} else if prev != nil && cur != nil && !replaced(prev, e) {
			if err := m.element(want.ID, prev, e); err != nil {
				return fmt.Errorf("%s: element %s: %w", where, e.Id, err)
			}
			if moved[e.Id] {
				if err := m.move(slides.Op{Type: slides.OpMoveElement, Slide: want.ID, Element: e.Id}, ids(now.Elements, deckElemID), e.Id, order); err != nil {
					return err
				}
			}
			order = append(order, id)
			continue
		}
		switch {
		case prev != nil && cur == nil && equalElements(prev, e):
			continue
		case prev != nil && cur == nil:
			m.note("%s: %s was deleted meanwhile, but you changed it: it is back", where, e.Id)
			e = filledElement(e, prev)
		case prev != nil && !m.touched(want.ID, e.Id):
			// Another kind of element under the same id.
			e = filledElement(e, prev)
			if _, err := m.submit(slides.Op{Type: slides.OpDeleteElement, Slide: want.ID, Element: e.Id}); err != nil {
				return err
			}
		case cur != nil:
			id = free(e.Id, func(id string) bool { x, _ := now.ElementByID(id); return x == nil })
			m.note("%s: %s was added or changed on both sides: yours is now %s", where, e.Id, id)
		}
		now, _ = m.deck().SlideByID(want.ID)
		op.Element, op.Index = id, after(ids(now.Elements, deckElemID), order)
		pool := newWirePool()
		data, err := e.build(id, m.author, pool)
		if err != nil {
			return fmt.Errorf("%s: element %s: %w", where, e.Id, err)
		}
		op.ElementData, op.Pool = data, pool.entries()
		if _, err := m.submit(op); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		order = append(order, id)
	}

	keep := ids(want.Elements, elementID)
	for _, e := range was.Elements {
		if slices.Contains(keep, e.Id) {
			continue
		}
		now, _ := m.deck().SlideByID(want.ID)
		if cur, _ := now.ElementByID(e.Id); cur == nil {
			continue
		}
		if m.touched(want.ID, e.Id) {
			m.note("%s: %s was changed meanwhile: it is not deleted", where, e.Id)
			continue
		}
		if _, err := m.submit(slides.Op{Type: slides.OpDeleteElement, Slide: want.ID, Element: e.Id}); err != nil {
			return err
		}
	}
	return nil
}

// replaced: no op changes the type or the role of an element.
func replaced(a, b *Element) bool { return a.Type != b.Type || a.Role != b.Role }

func (m *merger) element(slide string, was, want *Element) error {
	s, _ := m.deck().SlideByID(slide)
	cur, _ := s.ElementByID(want.Id)
	where := "slide " + slide + ": " + want.Id
	num := func(name string, a, b, now float64) *float64 { return change(m, where, name, a, round(b), round(now)) }
	str := func(name, a, b, now string) *string { return change(m, where, name, a, b, now) }
	p := slides.ElementPatch{
		X: num("x", was.X, want.X, cur.X), Y: num("y", was.Y, want.Y, cur.Y),
		W: num("w", was.W, want.W, cur.W), H: num("h", was.H, want.H, cur.H),
		Rot:         num("rot", was.Rot, want.Rot, cur.Rot),
		Shape:       str("shape", was.Shape, want.Shape, cur.Shape),
		Fill:        str("fill", was.Fill, want.Fill, cur.Fill),
		Stroke:      str("stroke", was.Stroke, want.Stroke, cur.Stroke),
		StrokeWidth: num("strokeWidth", was.StrokeWidth, want.StrokeWidth, cur.StrokeWidth),
		FontSize:    num("fontSize", was.FontSize, want.FontSize, cur.FontSize),
		Color:       str("color", was.Color, want.Color, cur.Color),
		Font:        str("font", was.Font, want.Font, cur.Font),
		Align:       str("align", was.Align, want.Align, cur.Align),
		VAlign:      str("valign", was.VAlign, want.VAlign, cur.VAlign),
		Asset:       str("asset", was.Asset, want.Asset, cur.Asset),
		Alt:         str("alt", was.Alt, want.Alt, cur.Alt),
	}
	if p != (slides.ElementPatch{}) {
		if _, err := m.submit(slides.Op{Type: slides.OpSetElement, Slide: slide, Element: want.Id, Props: &p}); err != nil {
			return err
		}
	}
	if !hasText(want.Type) {
		return nil
	}
	return m.text(slide, want.Id, was.Text, want.Text)
}

// text merges a changed text: the change against base goes through the same
// rebase as the typing of someone who was offline.
func (m *merger) text(slide, element string, was, want Text) error {
	if want == nil || was.equal(want) {
		return nil
	}
	op := slides.Op{Type: slides.OpText, Slide: slide, Element: element}
	op.Cid = m.cid(op)
	if m.done(op.Cid) || m.done(op.Cid+"b") {
		return nil
	}
	find := func(d *slides.Deck) (string, []cell, Text, func(author string, pool *wirePool) string, error) {
		s, _ := d.SlideByID(slide)
		t := s.Notes
		if element != "" {
			e, _ := s.ElementByID(element)
			t = *e.Text
		}
		now, cells, err := textOf(t, &d.Pool)
		return t.Text, cells, now, func(author string, pool *wirePool) string {
			return changesetBetween(t, cells, want.cells(), author, pool)
		}, err
	}
	_, _, now, _, err := find(m.deck())
	if err != nil {
		return err
	}
	if now.equal(want) {
		return nil
	}
	_, _, _, diff, err := find(m.base)
	if err != nil {
		return err
	}
	pool := newWirePool()
	if op.Changeset = diff(m.author, pool); op.Changeset == "" {
		return nil
	}
	op.Pool = pool.entries()
	reached, err := m.submit(op)
	if err != nil || reached {
		return err
	}
	// The text was deleted and brought back meanwhile, so nothing links it
	// to base any more: change it as it is now.
	m.ops = m.ops[:len(m.ops)-1]
	_, _, _, diff, err = find(m.deck())
	if err != nil {
		return err
	}
	pool = newWirePool()
	op.Changeset, op.Pool, op.Cid = diff(m.author, pool), pool.entries(), op.Cid+"b"
	op.BaseRev = m.doc.Head()
	if _, err := m.doc.Submit(op); err != nil {
		return err
	}
	op.BaseRev = AtHead
	m.ops = append(m.ops, op)
	return nil
}

// AtHead as an op's BaseRev: it is made for the state right before it.
const AtHead = -1

func (t Text) equal(o Text) bool {
	return slices.EqualFunc(t, o, func(a, b line) bool { return a.list == b.list && slices.Equal(a.chars, b.chars) })
}

// equalElements: the folder says the same about both.
func equalElements(was, want *Element) bool {
	return was.Element == want.Element && (want.Text == nil || was.Text.equal(want.Text))
}

func equalSlides(was, want *Slide) bool {
	return was.Layout == want.Layout && was.Background == want.Background && was.Hidden == want.Hidden &&
		(want.Notes == nil || was.Notes.equal(want.Notes)) && slices.EqualFunc(was.Elements, want.Elements, equalElements)
}

// filled takes the texts the folder does not mention from before.
func filled(s, was *Slide) *Slide {
	c := *s
	if c.Notes == nil {
		c.Notes = was.Notes
	}
	c.Elements = slices.Clone(s.Elements)
	for i, e := range c.Elements {
		for _, o := range was.Elements {
			if o.Id == e.Id {
				c.Elements[i] = filledElement(e, o)
			}
		}
	}
	return &c
}

func filledElement(e, was *Element) *Element {
	if e.Text != nil || was.Text == nil || !hasText(e.Type) {
		return e
	}
	c := *e
	c.Text = was.Text
	return &c
}

func (s *Slide) build(id, author string, pool *wirePool) (*slides.Slide, error) {
	out := &slides.Slide{Id: id, Layout: s.Layout, Background: s.Background, Hidden: s.Hidden, Elements: []*slides.Element{}}
	var err error
	if out.Notes, err = s.Notes.orEmpty().attributed(author, pool); err != nil {
		return nil, err
	}
	for _, e := range s.Elements {
		b, err := e.build(e.Id, author, pool)
		if err != nil {
			return nil, err
		}
		out.Elements = append(out.Elements, b)
	}
	return out, nil
}

func (e *Element) build(id, author string, pool *wirePool) (*slides.Element, error) {
	out := e.Element
	out.Id = id
	if hasText(e.Type) {
		t, err := e.Text.orEmpty().attributed(author, pool)
		if err != nil {
			return nil, err
		}
		out.Text = &t
	}
	return &out, nil
}

func (t Text) orEmpty() Text {
	if t == nil {
		return Text{{}}
	}
	return t
}

// Same reports whether folder says nothing else than base.
func Same(base, folder *Deck) bool {
	return base.Title == folder.Title && base.Width == folder.Width && base.Height == folder.Height && base.Theme == folder.Theme &&
		slices.EqualFunc(base.Slides, folder.Slides, func(a, b *Slide) bool { return a.ID == b.ID && equalSlides(a, b) })
}
