package slidesfmt

import (
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hash = "3a7bd3e2360a3d29eea436fcfb7e44c735d117c42d1c1835420b6b9942dd4f1b"

func ptr[T any](v T) *T { return &v }

func write(t *testing.T, d *slides.Deck) Folder {
	t.Helper()
	f, err := Write(d, func(h string) string { return h + ".png" })
	require.NoError(t, err)
	return f
}

func read(t *testing.T, f Folder) *Deck {
	t.Helper()
	d, err := Read(f, nil)
	require.NoError(t, err)
	return d
}

func submit(t *testing.T, doc *slides.Document, op slides.Op) {
	t.Helper()
	op.BaseRev = doc.Head()
	require.NoError(t, func() error { _, err := doc.Submit(op); return err }())
}

func typeText(t *testing.T, doc *slides.Document, slide, element string, at, del int, s string) {
	t.Helper()
	sl, _ := doc.Deck().SlideByID(slide)
	text := sl.Notes.Text
	if element != "" {
		e, _ := sl.ElementByID(element)
		text = e.Text.Text
	}
	cs, err := changeset.MakeSplice(text, at, del, s, nil, nil)
	require.NoError(t, err)
	submit(t, doc, slides.Op{Type: slides.OpText, Slide: slide, Element: element, Changeset: cs})
}

func copyOf(doc *slides.Document) *slides.Document {
	return slides.NewDocumentAt(doc.Deck().Clone(), doc.Log())
}

// talk has a title slide s1 and slides a, b, c.
func talk(t *testing.T) *slides.Document {
	doc := slides.NewDocument(slides.NewDeck())
	typeText(t, doc, "s1", "title", 0, 0, "Quarterly report")
	for i, id := range []string{"a", "b", "c"} {
		submit(t, doc, slides.Op{Type: slides.OpAddSlide, Slide: id, Index: i + 1, SlideData: slides.NewSlide(id, "title-content", 1920, 1080)})
		typeText(t, doc, id, "title", 0, 0, "Slide "+id)
		typeText(t, doc, id, "body", 0, 0, "one two three\nfour five six")
	}
	submit(t, doc, slides.Op{Type: slides.OpAddElement, Slide: "a", Element: "logo", Index: 2,
		ElementData: &slides.Element{Id: "logo", Type: slides.TypeImage, X: 1700.123456, Y: 40, W: 160, H: 90, Asset: hash, Alt: `Our "logo": 1`}})
	return doc
}

func TestFolder(t *testing.T) {
	d := talk(t).Deck()
	d.Title = "Q3: numbers"
	d.Theme = slides.Theme{Background: "#ffffff", Font: "Inter"}
	f := write(t, d)
	assert.Equal(t, []string{"deck.yaml", "slides/01-s1.md", "slides/02-a.md", "slides/03-b.md", "slides/04-c.md"}, slices.Sorted(maps.Keys(f)))
	assert.Equal(t, `format: etherpad-slides/1
title: "Q3: numbers"
size: [1920, 1080]
theme:
  background: "#ffffff"
  font: Inter
slides:
  - s1
  - a
  - b
  - c
`, f[DeckFile])
	assert.Equal(t, `---
id: a
layout: title-content
elements:
  - {id: title, type: text, x: 115.2, y: 64.8, w: 1689.6, h: 151.2, fontSize: 60, align: left, valign: middle, role: title}
  - {id: body, type: text, x: 115.2, y: 259.2, w: 1689.6, h: 712.8, fontSize: 36, align: left, valign: top, role: body}
  - {id: logo, type: image, x: 1700.12, y: 40, w: 160, h: 90, asset: "`+hash+`.png", alt: "Our \"logo\": 1"}
---

<!-- title -->
# Slide a

<!-- body -->
one two three
four five six

<!-- notes -->
`, f["slides/02-a.md"])

	want, err := FromDeck(d)
	require.NoError(t, err)
	assert.Equal(t, want, read(t, f))

	// As Git for Windows checks it out.
	for k, v := range f {
		f[k] = strings.ReplaceAll(v, "\n", "\r\n")
	}
	assert.Equal(t, want, read(t, f))
}

func TestReadSaysWhatIsWrong(t *testing.T) {
	good := write(t, talk(t).Deck())
	for name, c := range map[string]struct{ file, old, new, err string }{
		"unquoted colour": {"slides/02-a.md", "layout: title-content", "background: #fff", "slides/02-a.md: line 3: background has no value (a colour needs quotes"},
		"typo":            {"slides/02-a.md", "fontSize", "fontsize", "field fontsize not found"},
		"unknown section": {"slides/02-a.md", "<!-- body -->", "<!-- bdy -->", `there is no text box or shape "bdy"`},
		"twice":           {"slides/02-a.md", "<!-- body -->", "<!-- title -->", "is there twice"},
		"text nowhere":    {"slides/02-a.md", "<!-- title -->\n", "", "belongs to no element"},
		"no image":        {"slides/02-a.md", hash + ".png", "logo.png", "assets/logo.png does not exist"},
		"not listed":      {DeckFile, "  - b\n", "", "is not listed"},
		"no file":         {DeckFile, "  - b\n", "  - b\n  - x\n", "has no file"},
		"later format":    {DeckFile, "slides/1", "slides/2", "this version reads"},
		"same id":         {"slides/03-b.md", "id: b\n", "id: a\n", "is in 02-a.md already"},
	} {
		f := maps.Clone(good)
		require.Contains(t, f[c.file], c.old, name)
		f[c.file] = strings.Replace(f[c.file], c.old, c.new, 1)
		_, err := Read(f, nil)
		assert.ErrorContains(t, err, c.err, name)
	}
}

// push merges a changed folder, checks that the ops give on the real
// document what they gave on the copy, and that a repeated push does nothing.
func push(t *testing.T, doc *slides.Document, base *slides.Deck, rev int, f Folder) []string {
	t.Helper()
	try := copyOf(doc)
	folder := read(t, f)
	ops, notes, err := Merge(try, base, rev, folder, "a.me", "push1")
	require.NoError(t, err)
	for i, op := range ops {
		if op.BaseRev == AtHead {
			op.BaseRev = doc.Head()
		}
		_, dup, err := doc.SubmitOnce(op)
		require.NoError(t, err)
		require.False(t, dup)
		if i == len(ops)/2 { // the connection broke here once
			half := copyOf(doc)
			_, _, err := Merge(half, base, rev, folder, "a.me", "push1")
			require.NoError(t, err)
			require.Equal(t, write(t, try.Deck()), write(t, half.Deck()))
		}
	}
	require.Equal(t, write(t, try.Deck()), write(t, doc.Deck()))
	again, _, err := Merge(copyOf(doc), base, rev, folder, "a.me", "push1")
	require.NoError(t, err)
	require.Empty(t, again)
	return notes
}

func slideIDs(d *slides.Deck) string { return strings.Join(ids(d.Slides, deckSlideID), " ") }

func edit(f Folder, file, old, new string) {
	if !strings.Contains(f[file], old) {
		panic(file + " has no " + old)
	}
	f[file] = strings.Replace(f[file], old, new, 1)
}

func boxOf(d *slides.Deck, slide, id string) *slides.Element {
	s, _ := d.SlideByID(slide)
	e, _ := s.ElementByID(id)
	return e
}

func TestPushMergesWithOthers(t *testing.T) {
	doc := talk(t)
	base, rev := doc.Deck().Clone(), doc.Head()
	f := write(t, base)

	// In the folder: text, a colour, a new slide, another order, one deleted.
	edit(f, "slides/02-a.md", "four five six", "four **5** six\n- seven")
	edit(f, "slides/02-a.md", "fontSize: 60", `fontSize: 70, color: "#ff0000"`)
	edit(f, DeckFile, "  - s1\n  - a\n  - b\n  - c\n", "  - c\n  - s1\n  - new\n  - a\n")
	delete(f, "slides/03-b.md")
	f["slides/new.md"] = "---\nid: new\nelements:\n  - {id: t, type: text, x: 1, y: 2, w: 300, h: 40}\n---\n<!-- t -->\nHello"

	// Meanwhile in the browser: the same text, the same box, a slide.
	typeText(t, doc, "a", "body", 0, 0, "zero ")
	typeText(t, doc, "a", "body", len("zero one two three\nfour five six"), 0, "!")
	submit(t, doc, slides.Op{Type: slides.OpSetElement, Slide: "a", Element: "title", Props: &slides.ElementPatch{X: ptr(7.0)}})
	submit(t, doc, slides.Op{Type: slides.OpAddSlide, Slide: "theirs", Index: 4, SlideData: slides.NewSlide("theirs", "blank", 1920, 1080)})

	notes := push(t, doc, base, rev, f)
	assert.Empty(t, notes)
	d := doc.Deck()
	assert.Equal(t, "c s1 new a theirs", slideIDs(d))
	body, _, err := textOf(*boxOf(d, "a", "body").Text, &d.Pool)
	require.NoError(t, err)
	assert.Equal(t, "zero one two three\nfour **5** six!\n- seven", strings.ReplaceAll(md(body), "six\n- seven!", "six!\n- seven"))
	title := boxOf(d, "a", "title")
	assert.Equal(t, []any{7.0, 70.0, "#ff0000"}, []any{title.X, title.FontSize, title.Color})
	assert.Equal(t, "Hello\n", boxOf(d, "new", "t").Text.Text)
	assert.InDelta(t, 1700.123456, boxOf(d, "a", "logo").X, 1e-9, "rounding in the file is no change")
}

func TestPushLosesNothing(t *testing.T) {
	doc := talk(t)
	base, rev := doc.Deck().Clone(), doc.Head()
	f := write(t, base)

	delete(f, "slides/03-b.md") // deleted here, changed there
	edit(f, DeckFile, "  - b\n", "")
	edit(f, "slides/04-c.md", "one two", "one 2") // changed here, deleted there
	edit(f, "slides/02-a.md", "\n<!-- body -->\none two three\nfour five six\n", "")
	edit(f, "slides/02-a.md", "  - {id: body, type: text, x: 115.2, y: 259.2, w: 1689.6, h: 712.8, fontSize: 36, align: left, valign: top, role: body}\n", "")
	edit(f, "slides/02-a.md", "x: 115.2", "x: 1")
	edit(f, "slides/01-s1.md", "Quarterly", "Yearly") // the box was deleted and brought back there
	edit(f, DeckFile, "  - a\n", "  - a\n  - twin\n")
	f["slides/x.md"] = "---\nid: twin\nbackground: \"#111111\"\n---\n"

	typeText(t, doc, "b", "", 0, 0, "a note")
	submit(t, doc, slides.Op{Type: slides.OpDeleteSlide, Slide: "c"})
	typeText(t, doc, "a", "body", 0, 0, "new: ")
	submit(t, doc, slides.Op{Type: slides.OpSetElement, Slide: "a", Element: "title", Props: &slides.ElementPatch{X: ptr(2.0)}})
	twin := slides.NewSlide("twin", "blank", 1920, 1080)
	twin.Background = "#222222"
	submit(t, doc, slides.Op{Type: slides.OpAddSlide, Slide: "twin", Index: 4, SlideData: twin})
	back := boxOf(doc.Deck(), "s1", "title").Clone()
	submit(t, doc, slides.Op{Type: slides.OpDeleteElement, Slide: "s1", Element: "title"})
	submit(t, doc, slides.Op{Type: slides.OpAddElement, Slide: "s1", Element: "title", ElementData: back})

	notes := push(t, doc, base, rev, f)
	d := doc.Deck()
	s, _ := d.SlideByID("b")
	assert.Equal(t, "a note\n", s.Notes.Text)
	assert.Equal(t, "one 2 three\nfour five six\n", boxOf(d, "c", "body").Text.Text)
	assert.Equal(t, "new: one two three\nfour five six\n", boxOf(d, "a", "body").Text.Text)
	assert.Equal(t, 1.0, boxOf(d, "a", "title").X)
	assert.Equal(t, "Yearly report\n", boxOf(d, "s1", "title").Text.Text)
	mine, _ := d.SlideByID("twin-2")
	theirs, _ := d.SlideByID("twin")
	assert.Equal(t, "#111111", mine.Background)
	assert.Equal(t, "#222222", theirs.Background)
	assert.Len(t, notes, 5, strings.Join(notes, "\n"))
}

func TestAnotherKindOfElement(t *testing.T) {
	doc := talk(t)
	base, rev := doc.Deck().Clone(), doc.Head()
	f := write(t, base)
	edit(f, "slides/02-a.md", "{id: body, type: text,", "{id: body, type: shape, shape: ellipse,")
	assert.Empty(t, push(t, doc, base, rev, f))
	e := boxOf(doc.Deck(), "a", "body")
	assert.Equal(t, "ellipse", e.Shape)
	assert.Equal(t, "one two three\nfour five six\n", e.Text.Text)
	s, _ := doc.Deck().SlideByID("a")
	assert.Equal(t, "title body logo", strings.Join(ids(s.Elements, deckElemID), " "))
}

// Someone else made the box an image under the same id.
func TestElementReplacedMeanwhile(t *testing.T) {
	for _, change := range []bool{false, true} {
		doc := talk(t)
		base, rev := doc.Deck().Clone(), doc.Head()
		f := write(t, base)
		submit(t, doc, slides.Op{Type: slides.OpDeleteElement, Slide: "a", Element: "body"})
		submit(t, doc, slides.Op{Type: slides.OpAddElement, Slide: "a", Element: "body", ElementData: &slides.Element{Id: "body", Type: slides.TypeImage, Asset: hash}})
		if change {
			edit(f, "slides/02-a.md", "one two", "one 2")
		}
		assert.Len(t, push(t, doc, base, rev, f), map[bool]int{true: 1}[change])
		assert.Equal(t, slides.TypeImage, boxOf(doc.Deck(), "a", "body").Type)
		if change {
			assert.Equal(t, "one 2 three\nfour five six\n", boxOf(doc.Deck(), "a", "body-2").Text.Text)
		}
	}
}

func TestSame(t *testing.T) {
	d := talk(t).Deck()
	f := write(t, d)
	base := read(t, f)
	assert.True(t, Same(base, read(t, f)))
	for _, c := range [][3]string{{DeckFile, "  - a\n  - b\n", "  - b\n  - a\n"}, {DeckFile, "title: ", "title: x"}, {"slides/02-a.md", "one two", "one 2"}, {"slides/02-a.md", "x: 115.2", "x: 115"}} {
		g := maps.Clone(f)
		g[c[0]] = strings.Replace(g[c[0]], c[1], c[2], 1)
		if c[0] == DeckFile && c[2] == "title: x" {
			g[c[0]] = strings.Replace(f[c[0]], `title: ""`, "title: x", 1)
		}
		assert.False(t, Same(base, read(t, g)), c[2])
	}
}

func TestAllSlidesReplaced(t *testing.T) {
	doc := slides.NewDocument(slides.NewDeck())
	base := doc.Deck().Clone()
	f := write(t, talk(t).Deck())
	edit(f, DeckFile, "  - s1\n", "")
	delete(f, "slides/01-s1.md")
	assert.Empty(t, push(t, doc, base, 0, f))
	want := read(t, f)
	got, err := FromDeck(doc.Deck())
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestBadValuesAreRefused(t *testing.T) {
	doc := talk(t)
	base := doc.Deck().Clone()
	for _, c := range [][2]string{{"fontSize: 60", "fontSize: -1"}, {"align: left", "align: up"}, {"id: logo", "id: a b"}} {
		f := write(t, base)
		edit(f, "slides/02-a.md", c[0], c[1])
		_, _, err := Merge(copyOf(doc), base, doc.Head(), read(t, f), "", "p")
		assert.Error(t, err, c[1])
	}
}

// Two people change a deck at random, one in the folder: without the other's
// changes the push gives exactly the folder; with them, no typed word of
// either is lost where its box still stands.
func TestRandomPushes(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 300 {
		doc := talk(t)
		base, rev := doc.Deck().Clone(), doc.Head()

		local := copyOf(doc)
		mutate(t, r, local, "L", 1+r.IntN(8))
		f := write(t, local.Deck())

		alone := copyOf(doc)
		require.Empty(t, push(t, alone, base, rev, f))
		want, err := FromDeck(local.Deck())
		require.NoError(t, err)
		got, err := FromDeck(alone.Deck())
		require.NoError(t, err)
		require.Equal(t, want, got)

		mutate(t, r, doc, "T", 1+r.IntN(8))
		theirs := doc.Deck().Clone()
		push(t, doc, base, rev, f)
		for _, side := range []*slides.Deck{local.Deck(), theirs} {
			for _, s := range side.Slides {
				for _, e := range s.Elements {
					if e.Text == nil {
						continue
					}
					now := ""
					for _, id := range []string{s.Id, s.Id + "-2"} {
						if x, _ := doc.Deck().SlideByID(id); x != nil {
							for _, el := range []string{e.Id, e.Id + "-2"} {
								if y, _ := x.ElementByID(el); y != nil {
									now += y.Text.Text
								}
							}
						}
					}
					if now == "" {
						continue // deleted by the one who had not touched it
					}
					for _, w := range strings.Fields(e.Text.Text) {
						if strings.HasPrefix(w, "<") {
							require.Contains(t, now, w)
						}
					}
				}
			}
		}
	}
}

func mutate(t *testing.T, r *rand.Rand, doc *slides.Document, who string, n int) {
	for i := range n {
		d := doc.Deck()
		s := d.Slides[r.IntN(len(d.Slides))]
		switch k := r.IntN(8); {
		case k < 3 && len(s.Elements) > 0:
			e := s.Elements[r.IntN(len(s.Elements))]
			if e.Text == nil {
				continue
			}
			at := 0
			for j, c := range e.Text.Text { // between words
				if (c == ' ' || c == '\n') && r.IntN(3) == 0 {
					at = j
				}
			}
			typeText(t, doc, s.Id, e.Id, at, 0, " <"+who+string(rune('a'+i))+"> ")
		case k == 3:
			submit(t, doc, slides.Op{Type: slides.OpMoveSlide, Slide: s.Id, Index: r.IntN(len(d.Slides))})
		case k == 4:
			id := "n" + string(rune('a'+r.IntN(3)))
			submit(t, doc, slides.Op{Type: slides.OpAddSlide, Slide: id, Index: r.IntN(5), SlideData: slides.NewSlide(id, "title", 1920, 1080)})
		case k == 5:
			submit(t, doc, slides.Op{Type: slides.OpDeleteSlide, Slide: s.Id})
		case k == 6 && len(s.Elements) > 0:
			e := s.Elements[r.IntN(len(s.Elements))]
			submit(t, doc, slides.Op{Type: slides.OpMoveElement, Slide: s.Id, Element: e.Id, Index: r.IntN(len(s.Elements))})
		case len(s.Elements) > 0:
			e := s.Elements[r.IntN(len(s.Elements))]
			if r.IntN(2) == 0 {
				submit(t, doc, slides.Op{Type: slides.OpDeleteElement, Slide: s.Id, Element: e.Id})
			} else {
				submit(t, doc, slides.Op{Type: slides.OpSetElement, Slide: s.Id, Element: e.Id, Props: &slides.ElementPatch{X: ptr(r.Float64() * 1000)}})
			}
		}
	}
}

func TestMovedIDs(t *testing.T) {
	assert.Equal(t, map[string]bool{"c": true}, movedIDs([]string{"a", "b", "c", "x"}, []string{"c", "a", "n", "b"}))
	assert.Empty(t, movedIDs([]string{"a", "b"}, []string{"a", "n", "b"}))
}
