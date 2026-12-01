package slides

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T { return &v }

// splice is a changeset on text inserting ins at start after deleting ndel.
func splice(t *testing.T, text string, start, ndel int, ins string, d *Deck) string {
	t.Helper()
	cs, err := changeset.MakeSplice(text, start, ndel, ins, nil, &d.Pool)
	require.NoError(t, err)
	return cs
}

func textBox(id string) *Element {
	t := EmptyText()
	return &Element{Id: id, Type: TypeText, X: 10, Y: 20, W: 300, H: 100, Text: &t}
}

func submit(t *testing.T, doc *Document, op Op) int {
	t.Helper()
	rev, err := doc.Submit(op)
	require.NoError(t, err)
	return rev
}

func TestNewDeck(t *testing.T) {
	d := NewDeck()
	require.Len(t, d.Slides, 1)
	s := d.Slides[0]
	assert.Equal(t, "title", s.Layout)
	require.Len(t, s.Elements, 2)
	assert.Equal(t, "title", s.Elements[0].Role)
	assert.Equal(t, "\n", s.Elements[0].Text.Text)
	require.NoError(t, s.Validate())
	for _, l := range Layouts {
		require.NoError(t, NewSlide("x", l, 1920, 1080).Validate(), l)
	}
}

func TestStructuralOps(t *testing.T) {
	doc := NewDocument(NewDeck())
	submit(t, doc, Op{Type: OpAddSlide, Slide: "s2", Index: 5, SlideData: NewSlide("s2", "blank", 1920, 1080)})
	submit(t, doc, Op{Type: OpAddSlide, Slide: "s3", Index: 0, SlideData: NewSlide("s3", "section", 1920, 1080)})
	ids := func() []string {
		var out []string
		for _, s := range doc.Deck().Slides {
			out = append(out, s.Id)
		}
		return out
	}
	assert.Equal(t, []string{"s3", "s1", "s2"}, ids())
	submit(t, doc, Op{Type: OpMoveSlide, Slide: "s3", Index: 9})
	assert.Equal(t, []string{"s1", "s2", "s3"}, ids())

	submit(t, doc, Op{Type: OpAddElement, Slide: "s2", Element: "a", ElementData: textBox("a")})
	submit(t, doc, Op{Type: OpAddElement, Slide: "s2", Element: "b", Index: 0,
		ElementData: &Element{Id: "b", Type: TypeShape, Shape: "ellipse", W: 10, H: 10, Fill: "#ff0000", Text: ptr(EmptyText())}})
	s2, _ := doc.Deck().SlideByID("s2")
	assert.Equal(t, "b", s2.Elements[0].Id)
	submit(t, doc, Op{Type: OpMoveElement, Slide: "s2", Element: "b", Index: 1})
	assert.Equal(t, "b", s2.Elements[1].Id)

	// Concurrent moves and recolours of the same box all stick.
	base := doc.Head()
	submit(t, doc, Op{Type: OpSetElement, BaseRev: base, Slide: "s2", Element: "a", Props: &ElementPatch{X: ptr(500.0)}})
	submit(t, doc, Op{Type: OpSetElement, BaseRev: base, Slide: "s2", Element: "a", Props: &ElementPatch{Fill: ptr("#00ff00")}})
	a, _ := s2.ElementByID("a")
	assert.Equal(t, 500.0, a.X)
	assert.Equal(t, "#00ff00", a.Fill)

	// Bad values are refused.
	_, err := doc.Submit(Op{Type: OpSetElement, BaseRev: doc.Head(), Slide: "s2", Element: "a", Props: &ElementPatch{Fill: ptr("red;background:url(x)")}})
	assert.Error(t, err)
	_, err = doc.Submit(Op{Type: OpSetElement, BaseRev: doc.Head(), Slide: "s2", Element: "a", Props: &ElementPatch{W: ptr(-1.0)}})
	assert.Error(t, err)

	submit(t, doc, Op{Type: OpSetSlide, Slide: "s2", SlideProps: &SlidePatch{Background: ptr("#123456"), Hidden: ptr(true)}})
	assert.Equal(t, "#123456", s2.Background)
	assert.True(t, s2.Hidden)

	submit(t, doc, Op{Type: OpDeleteElement, Slide: "s2", Element: "a"})
	_, i := s2.ElementByID("a")
	assert.Equal(t, -1, i)

	// The last slide is never deleted.
	submit(t, doc, Op{Type: OpDeleteSlide, Slide: "s1"})
	submit(t, doc, Op{Type: OpDeleteSlide, Slide: "s2"})
	submit(t, doc, Op{Type: OpDeleteSlide, Slide: "s3"})
	assert.Equal(t, []string{"s3"}, ids())
	assert.True(t, doc.Log()[len(doc.Log())-1].Noop)

	submit(t, doc, Op{Type: OpSetDeck, Deck: &DeckPatch{Title: ptr("Talk"), Theme: &ThemePatch{Accent: ptr("#ff8800")}}})
	assert.Equal(t, "Talk", doc.Deck().Title)
}

func TestOpsOnGoneTargetsAreNoops(t *testing.T) {
	doc := NewDocument(NewDeck())
	submit(t, doc, Op{Type: OpAddSlide, Slide: "s2", Index: 1, SlideData: NewSlide("s2", "title", 1920, 1080)})
	base := doc.Head()
	submit(t, doc, Op{Type: OpDeleteSlide, BaseRev: base, Slide: "s2"})
	submit(t, doc, Op{Type: OpSetElement, BaseRev: base, Slide: "s2", Element: "title", Props: &ElementPatch{X: ptr(1.0)}})
	submit(t, doc, Op{Type: OpText, BaseRev: base, Slide: "s2", Element: "title", Changeset: splice(t, "\n", 0, 0, "hi", doc.Deck())})
	for _, op := range doc.Log()[base+1:] {
		assert.True(t, op.Noop, op.Type)
	}
	// Adding what exists: the first wins.
	submit(t, doc, Op{Type: OpAddSlide, Slide: "s1", SlideData: NewSlide("s1", "blank", 1920, 1080)})
	assert.True(t, doc.Log()[doc.Head()-1].Noop)
	assert.Len(t, doc.Deck().Slides[0].Elements, 2)
}

func TestConcurrentTypingInOneBox(t *testing.T) {
	doc := NewDocument(NewDeck())
	d := doc.Deck()
	base := doc.Head()
	// Two people type into the empty title at the same time.
	submit(t, doc, Op{Type: OpText, BaseRev: base, Slide: "s1", Element: "title", Changeset: splice(t, "\n", 0, 0, "Hello", d)})
	submit(t, doc, Op{Type: OpText, BaseRev: base, Slide: "s1", Element: "title", Changeset: splice(t, "\n", 0, 0, "World", d)})
	got := d.Slides[0].Elements[0].Text.Text
	assert.Contains(t, got, "Hello")
	assert.Contains(t, got, "World")
	assert.Equal(t, len("HelloWorld\n"), len(got))

	// Notes are a text too.
	submit(t, doc, Op{Type: OpText, BaseRev: doc.Head(), Slide: "s1", Changeset: splice(t, "\n", 0, 0, "say hi", d)})
	assert.Equal(t, "say hi\n", d.Slides[0].Notes.Text)

	// Text of another box is untouched by Follow.
	base = doc.Head()
	submit(t, doc, Op{Type: OpText, BaseRev: base, Slide: "s1", Element: "subtitle", Changeset: splice(t, "\n", 0, 0, "sub", d)})
	cur := d.Slides[0].Elements[0].Text.Text
	submit(t, doc, Op{Type: OpText, BaseRev: base, Slide: "s1", Element: "title", Changeset: splice(t, cur, 0, 0, "> ", d)})
	assert.Equal(t, "> "+cur, d.Slides[0].Elements[0].Text.Text)
	assert.Equal(t, "sub\n", d.Slides[0].Elements[1].Text.Text)
}

func TestTextMustFit(t *testing.T) {
	doc := NewDocument(NewDeck())
	// Composed against a text of the wrong length.
	_, err := doc.Submit(Op{Type: OpText, Slide: "s1", Element: "title", Changeset: splice(t, "abc\n", 0, 0, "x", doc.Deck())})
	assert.Error(t, err)
	// Removing the final newline is refused.
	_, err = doc.Submit(Op{Type: OpText, Slide: "s1", Element: "title", Changeset: splice(t, "\n", 0, 1, "", doc.Deck())})
	assert.Error(t, err)
	// Attributes must be in the pool.
	_, err = doc.Submit(Op{Type: OpText, Slide: "s1", Element: "title", Changeset: "Z:1>1*5+1$x"})
	assert.Error(t, err)
	// Attributes come with the op, in the sender's numbering.
	d := doc.Deck()
	attrs := "*5"
	cs, err := changeset.MakeSplice("\n", 0, 0, "B", &attrs, nil)
	require.NoError(t, err)
	submit(t, doc, Op{Type: OpText, Slide: "s1", Element: "title", Changeset: cs, Pool: PoolEntries{5: {"bold", "true"}}})
	assert.Equal(t, "B\n", d.Slides[0].Elements[0].Text.Text)
	logged := doc.Log()[doc.Head()-1]
	assert.Equal(t, PoolEntries{0: {"bold", "true"}}, logged.Pool, "stored in the deck's numbering")
	assert.True(t, strings.HasPrefix(d.Slides[0].Elements[0].Text.Attribs, "*0"))
}

func TestValidation(t *testing.T) {
	bad := []Op{
		{Type: "nope"},
		{Type: OpAddSlide, Slide: "x"},
		{Type: OpAddSlide, Slide: "x", SlideData: NewSlide("y", "blank", 10, 10)},
		{Type: OpAddSlide, Slide: "bad id", SlideData: NewSlide("bad id", "blank", 10, 10)},
		{Type: OpAddElement, Slide: "s1", Element: "e", ElementData: &Element{Id: "e", Type: TypeShape, Shape: "blob"}},
		{Type: OpAddElement, Slide: "s1", Element: "e", ElementData: &Element{Id: "e", Type: TypeImage, Asset: "../etc/passwd"}},
		{Type: OpAddElement, Slide: "s1", Element: "e", ElementData: &Element{Id: "e", Type: TypeText}},
		{Type: OpAddElement, Slide: "s1", Element: "e", ElementData: &Element{Id: "e", Type: TypeImage, Asset: strings.Repeat("a", 64), Text: ptr(EmptyText())}},
		{Type: OpText, Slide: "s1", Element: "e"},
		{Type: OpSetDeck, Deck: &DeckPatch{Width: ptr(5)}},
		{Type: OpSetSlide, Slide: "s1", SlideProps: &SlidePatch{Layout: ptr("fancy")}},
		{Type: OpMoveSlide, Slide: "s1", Index: -1},
	}
	for _, op := range bad {
		assert.Error(t, op.Validate(), "%+v", op)
	}
	img := &Element{Id: "e", Type: TypeImage, Asset: strings.Repeat("a", 64), W: 1, H: 1}
	assert.NoError(t, Op{Type: OpAddElement, Slide: "s1", Element: "e", ElementData: img}.Validate())
}

func TestSnapshotRoundTrip(t *testing.T) {
	doc := NewDocument(NewDeck())
	d := doc.Deck()
	attrs := "*0"
	cs, err := changeset.MakeSplice("\n", 0, 0, "Hi", &attrs, nil)
	require.NoError(t, err)
	submit(t, doc, Op{Type: OpText, Slide: "s1", Element: "title", Changeset: cs, Pool: PoolEntries{0: {"bold", "true"}}})
	submit(t, doc, Op{Type: OpSetDeck, Deck: &DeckPatch{Title: ptr("T")}})
	b, err := json.Marshal(d)
	require.NoError(t, err)
	var back Deck
	require.NoError(t, json.Unmarshal(b, &back))
	b2, err := json.Marshal(&back)
	require.NoError(t, err)
	assert.JSONEq(t, string(b), string(b2))
	assert.Equal(t, 1, len(back.Pool.NumToAttrib))
	assert.Equal(t, "Hi\n", back.Slides[0].Elements[0].Text.Text)

	// A clone is independent.
	c := d.Clone()
	c.Slides[0].Elements[0].X = 999
	c.Pool.PutAttrib(apool.Attribute{Key: "italic", Value: "true"}, nil)
	assert.NotEqual(t, 999.0, d.Slides[0].Elements[0].X)
	assert.Equal(t, 1, len(d.Pool.NumToAttrib))
}

func TestConcurrentThemeChangesBothStick(t *testing.T) {
	doc := NewDocument(NewDeck())
	base := doc.Head()
	submit(t, doc, Op{Type: OpSetDeck, BaseRev: base, Deck: &DeckPatch{Theme: &ThemePatch{Accent: ptr("#ff8800")}}})
	submit(t, doc, Op{Type: OpSetDeck, BaseRev: base, Deck: &DeckPatch{Theme: &ThemePatch{Font: ptr("Inter")}}})
	assert.Equal(t, Theme{Accent: "#ff8800", Font: "Inter"}, doc.Deck().Theme)
	// "" clears a field.
	submit(t, doc, Op{Type: OpSetDeck, BaseRev: doc.Head(), Deck: &DeckPatch{Theme: &ThemePatch{Accent: ptr("")}}})
	assert.Equal(t, Theme{Font: "Inter"}, doc.Deck().Theme)
}

func TestResentOpIsNotAppliedTwice(t *testing.T) {
	doc := NewDocument(NewDeck())
	op := Op{Type: OpText, Cid: "c1", Slide: "s1", Element: "title", Changeset: splice(t, "\n", 0, 0, "Hi", doc.Deck())}
	rev, dup, err := doc.SubmitOnce(op)
	require.NoError(t, err)
	assert.False(t, dup)
	// Someone else types, then the first op arrives again (lost ack).
	submit(t, doc, Op{Type: OpText, BaseRev: rev, Slide: "s1", Element: "title", Changeset: splice(t, "Hi\n", 2, 0, "!", doc.Deck())})
	again, dup, err := doc.SubmitOnce(op)
	require.NoError(t, err)
	assert.True(t, dup)
	assert.Equal(t, rev, again)
	assert.Equal(t, "Hi!\n", doc.Deck().Slides[0].Elements[0].Text.Text)
	assert.Equal(t, 2, doc.Head())
}

func TestMalformedTextIsRefused(t *testing.T) {
	cases := map[string]apool.AText{
		"newline not counted":  {Text: "\n", Attribs: "+1"},
		"no final newline":     {Text: "ab", Attribs: "+2"},
		"too few chars":        {Text: "ab\n", Attribs: "|1+2"},
		"overflowing counts":   {Text: "a\n", Attribs: "+zzzzzzzzzzzz+zzzzzzzzzzzz"},
		"multi-line not at nl": {Text: "a\nb\n", Attribs: "|1+3+1"},
		"delete op":            {Text: "\n", Attribs: "|1-1"},
	}
	for name, at := range cases {
		assert.Error(t, checkAText(at), name)
	}
	assert.NoError(t, checkAText(apool.AText{Text: "a\nb\n", Attribs: "|2+4"}))
	assert.NoError(t, checkAText(apool.AText{Text: "ab\n", Attribs: "+1|1+2"}))
	e := textBox("x")
	e.Text = &apool.AText{Text: "\n", Attribs: "+1"}
	assert.Error(t, Op{Type: OpAddElement, Slide: "s1", Element: "x", ElementData: e}.Validate())
}

func TestMalformedSnapshotsAreErrors(t *testing.T) {
	for name, js := range map[string]string{
		"short pool entry":  `{"width":1,"height":1,"theme":{},"slides":[],"pool":{"numToAttrib":{"0":["bold"]},"nextNum":1}}`,
		"inconsistent pool": `{"width":1,"height":1,"theme":{},"slides":[],"pool":{"numToAttrib":{"0":["bold","true"]},"nextNum":0}}`,
		"null slide":        `{"width":1,"height":1,"theme":{},"slides":[null],"pool":{"numToAttrib":{},"nextNum":0}}`,
		"null element":      `{"width":1,"height":1,"theme":{},"slides":[{"id":"s","notes":{"text":"\n","attribs":"|1+1"},"elements":[null]}],"pool":{"numToAttrib":{},"nextNum":0}}`,
	} {
		var d Deck
		assert.Error(t, json.Unmarshal([]byte(js), &d), name)
	}
}

func TestLongSlideIdsMakeValidSlides(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, l := range Layouts {
		s := NewSlide(id, l, 1920, 1080)
		require.NoError(t, s.Validate(), l)
		require.NoError(t, Op{Type: OpAddSlide, Slide: id, SlideData: s}.Validate(), l)
	}
}

func TestPoolTravelsWithTheOps(t *testing.T) {
	doc := NewDocument(NewDeck())
	// Two senders with their own numbering.
	a := "*1"
	csA, err := changeset.MakeSplice("\n", 0, 0, "A", &a, nil)
	require.NoError(t, err)
	submit(t, doc, Op{Type: OpText, Slide: "s1", Element: "title", Changeset: csA,
		Pool: PoolEntries{1: {"italic", "true"}}})
	b := "*0*1"
	csB, err := changeset.MakeSplice("\n", 0, 0, "B", &b, nil)
	require.NoError(t, err)
	submit(t, doc, Op{Type: OpText, Slide: "s1", Element: "subtitle", Changeset: csB,
		Pool: PoolEntries{0: {"author", "a.x"}, 1: {"italic", "true"}}})
	// A new box with formatted text.
	box := textBox("box")
	box.Text = &apool.AText{Text: "C\n", Attribs: "*7+1|1+1"}
	submit(t, doc, Op{Type: OpAddElement, Slide: "s1", Element: "box", ElementData: box,
		Pool: PoolEntries{7: {"bold", "true"}}})
	require.Equal(t, 3, doc.Deck().Pool.NextNum)

	// Replaying the stored log rebuilds the same pool and texts.
	again := replay(t, doc.Log())
	assert.Equal(t, deckJSONOf(t, doc.Deck()), deckJSONOf(t, again))
	require.NoError(t, again.Pool.Check())

	// So does submitting the stored ops again (an instance catching up).
	doc2 := NewDocument(NewDeck())
	for _, op := range doc.Log() {
		op.BaseRev = doc2.Head()
		submit(t, doc2, op)
	}
	assert.Equal(t, deckJSONOf(t, doc.Deck()), deckJSONOf(t, doc2.Deck()))
}

func TestPoolIsCheckedAndRestored(t *testing.T) {
	doc := NewDocument(NewDeck())
	attrs := "*0"
	cs, err := changeset.MakeSplice("\n", 0, 0, "x", &attrs, nil)
	require.NoError(t, err)
	// Not an editor attribute.
	_, err = doc.Submit(Op{Type: OpText, Slide: "s1", Element: "title", Changeset: cs, Pool: PoolEntries{0: {"onclick", "x"}}})
	assert.Error(t, err)
	// Missing from the op's pool.
	_, err = doc.Submit(Op{Type: OpText, Slide: "s1", Element: "title", Changeset: cs})
	assert.Error(t, err)
	// A failing op leaves no attribute behind.
	bad, err := changeset.MakeSplice("abc\n", 0, 0, "x", &attrs, nil)
	require.NoError(t, err)
	_, err = doc.Submit(Op{Type: OpText, Slide: "s1", Element: "title", Changeset: bad, Pool: PoolEntries{0: {"bold", "true"}}})
	assert.Error(t, err)
	assert.Equal(t, 0, doc.Deck().Pool.NextNum)
	assert.Empty(t, doc.Deck().Pool.NumToAttrib)
}
