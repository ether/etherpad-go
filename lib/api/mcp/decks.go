package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ether/etherpad-go/lib/accounts"
	"github.com/ether/etherpad-go/lib/api/slidesio"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/slidesdoc"
	"github.com/ether/etherpad-go/lib/slidesfmt"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools for presentations read and write them in the format they have in
// Git (lib/slidesfmt). A change is made like a push: against the revision the
// client read, and merged with what others did since.

const (
	markdownHelp = "Texts are Markdown: **bold**, *italic*, ~~struck~~, <u>underlined</u>, lists with \"- \" and \"1. \" " +
		"(four spaces per level); each line is a line on the slide. "
	revisionHelp = "Give the latest revision you got from read_deck or a change of yours: what others changed since is merged and kept. "
)

func (s *Server) addDeckTools() {
	read := &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: no()}
	add := &sdk.ToolAnnotations{DestructiveHint: no(), OpenWorldHint: no()}
	change := &sdk.ToolAnnotations{DestructiveHint: yes(), OpenWorldHint: no()}
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "read_deck", Title: "Read a presentation",
		Description: "Returns a presentation (a pad of type slides) and its revision: its settings and, per slide, the elements " +
			"(position and size in pixels) followed by each one's text and the speaker notes as Markdown under <!-- id -->.",
		Annotations: read}, s.readDeck)
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "create_deck", Title: "Create a presentation",
		Description: "Creates a presentation, with slides if given. Fails if the pad exists. " + markdownHelp,
		Annotations: add}, s.createDeck)
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "add_slide", Title: "Add a slide",
		Description: "Adds a slide to a presentation, at the end or after another one. " + markdownHelp + revisionHelp,
		Annotations: add}, s.addSlide)
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "update_slide", Title: "Change a slide",
		Description: "Changes texts, notes or the background of a slide; what is not given stays. A text is given whole, " +
			"but only what differs changes: the rest keeps its author. " + markdownHelp + revisionHelp,
		Annotations: change}, s.updateSlide)
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "move_slide", Title: "Move a slide",
		Description: "Moves a slide behind another one, or to the start. " + revisionHelp,
		Annotations: add}, s.moveSlide)
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "delete_slide", Title: "Delete a slide",
		Description: "Deletes a slide, unless others changed it since the revision. The history keeps it. " + revisionHelp,
		Annotations: change}, s.deleteSlide)
	sdk.AddTool(s.mcp, &sdk.Tool{Name: "set_element", Title: "Change an element",
		Description: "Moves, resizes or styles an element of a slide; what is not given stays. Colours are like #ff8800. " + revisionHelp,
		Annotations: change}, s.setElement)
}

// A revision goes to clients with the time it was saved: a presentation that
// was deleted and made anew has the same numbers, but is not what they read.

func (s *Server) revision(id string, rev int) (string, error) {
	_, saved, err := s.store.Handler.SlidesManager().At(id, rev)
	return strconv.Itoa(rev) + "-" + strconv.FormatInt(saved, 36), err
}

// atRevision is the presentation as the client read it, and its number.
func (s *Server) atRevision(id, revision string) (*slides.Deck, int, error) {
	number, _, _ := strings.Cut(revision, "-")
	rev, err := strconv.Atoi(number)
	if err == nil {
		deck, saved, err := s.store.Handler.SlidesManager().At(id, rev)
		if err == nil && number+"-"+strconv.FormatInt(saved, 36) == revision {
			return deck, rev, nil
		}
		if err != nil && !errors.Is(err, slidesdoc.ErrNoRevision) {
			return nil, 0, err
		}
	}
	return nil, 0, fmt.Errorf("the presentation has no revision %q: read it again", revision)
}

// ── reading ──

type readDeckIn struct {
	Pad   string `json:"pad" jsonschema:"the presentation's id, as in its address /d/<id>"`
	Slide string `json:"slide,omitempty" jsonschema:"only the slide with this id"`
}

type deckSlide struct {
	ID       string `json:"id"`
	Markdown string `json:"markdown"`
}

type readDeckOut struct {
	Pad      string `json:"pad"`
	Revision string `json:"revision"`
	// Deck is deck.yaml: title, size, theme and the order of the slides.
	Deck   string      `json:"deck"`
	Slides []deckSlide `json:"slides"`
}

func (s *Server) readDeck(_ context.Context, req *sdk.CallToolRequest, in readDeckIn) (*sdk.CallToolResult, readDeckOut, error) {
	out := readDeckOut{Slides: []deckSlide{}}
	use, err := useOf(req)
	if err != nil {
		return nil, out, err
	}
	id, err := s.padID(use, in.Pad, accounts.ScopePadRead)
	if err != nil {
		return nil, out, err
	}
	unlock, err := s.store.PadManager.RLockPad(id)
	if err != nil {
		return nil, out, err
	}
	defer unlock()
	if err := s.isDeck(id); err != nil {
		return nil, out, err
	}
	doc, err := s.store.Handler.SlidesManager().Copy(id)
	if err != nil {
		return nil, out, err
	}
	files, err := slidesfmt.Write(doc.Deck(), func(hash string) string { return hash })
	if err != nil {
		return nil, out, err
	}
	if out.Revision, err = s.revision(id, doc.Head()); err != nil {
		return nil, out, err
	}
	out.Pad, out.Deck = id, files[slidesfmt.DeckFile]
	deck, err := slidesfmt.FromDeck(doc.Deck())
	if err != nil {
		return nil, out, err
	}
	for _, sl := range deck.Slides {
		if in.Slide == "" || in.Slide == sl.ID {
			out.Slides = append(out.Slides, deckSlide{sl.ID, sl.Markdown()})
		}
	}
	if in.Slide != "" && len(out.Slides) == 0 {
		return nil, out, noSlide(in.Slide, deck)
	}
	return nil, out, nil
}

func noSlide(id string, d *slidesfmt.Deck) error {
	have := make([]string, len(d.Slides))
	for i, sl := range d.Slides {
		have[i] = sl.ID
	}
	return fmt.Errorf("there is no slide %q; the slides are %s", id, strings.Join(have, ", "))
}

// isDeck checks that a pad is a presentation; the caller holds its lock.
func (s *Server) isDeck(id string) error {
	p, err := s.ofAnyType(id)
	if err != nil {
		return err
	}
	if p.DocumentType != "slides" {
		return fmt.Errorf("pad %q is no presentation; use read_pad and the other pad tools for text pads", id)
	}
	return nil
}

// ── changes ──

type deckOut struct {
	Pad      string `json:"pad"`
	Revision string `json:"revision"`
	// Slide is the slide as it is now, with everyone's changes.
	Slide *deckSlide `json:"slide,omitempty"`
	// Notes tell what others changed at the same places.
	Notes []string `json:"notes,omitempty"`
	// ChangedMeanwhile are other slides that changed since the revision given
	// ("deck" for the settings): read them again before changing them.
	ChangedMeanwhile []string `json:"changedMeanwhile,omitempty"`
}

// inDeck names a presentation and what the client knows of it.
type inDeck struct {
	Pad      string `json:"pad" jsonschema:"the presentation's id"`
	Revision string `json:"revision" jsonschema:"the revision you know, from read_deck or your last change"`
}

// changeDeck has fn change the presentation as it was at the revision the
// client read, and merges the difference into what it is now. fn returns the
// id of the slide to answer with ("" for none).
func (s *Server) changeDeck(req *sdk.CallToolRequest, in inDeck, fn func(d *slidesfmt.Deck, now *slides.Deck) (string, error)) (deckOut, error) {
	var out deckOut
	use, err := useOf(req)
	if err != nil {
		return out, err
	}
	id, err := s.padID(use, in.Pad, accounts.ScopePadWrite)
	if err != nil {
		return out, err
	}
	author, err := s.authorOf(use)
	if err != nil {
		return out, err
	}
	unlock, err := s.store.PadManager.LockPad(id)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := s.isDeck(id); err != nil {
		return out, err
	}
	manager := s.store.Handler.SlidesManager()
	doc, err := manager.Copy(id)
	if err != nil {
		return out, err
	}
	base, rev, err := s.atRevision(id, in.Revision)
	if err != nil {
		return out, err
	}
	want, err := slidesfmt.FromDeck(base)
	if err != nil {
		return out, err
	}
	slide, err := fn(want, doc.Deck())
	if err != nil {
		return out, err
	}
	before := doc.Head()
	ops, notes, err := slidesfmt.Merge(doc, base, rev, want, author, rand.Text())
	if err != nil {
		return out, err
	}
	if err := slidesio.Store(s.store, id, author, ops); err != nil {
		return out, errors.New("not everything could be stored: read the presentation again")
	}

	_, head, err := manager.State(id)
	if err != nil {
		return out, err
	}
	if out.Revision, err = s.revision(id, head); err != nil {
		return out, err
	}
	out.Pad, out.Notes = id, notes
	others := map[string]bool{}
	for _, op := range doc.Log()[rev:before] {
		switch {
		case op.Noop:
		case op.Slide == "":
			others["deck"] = true
		case op.Slide != slide:
			others[op.Slide] = true
		}
	}
	out.ChangedMeanwhile = slices.Sorted(maps.Keys(others))
	if slide != "" {
		deck, err := slidesfmt.FromDeck(doc.Deck())
		if err != nil {
			return out, err
		}
		for _, sl := range deck.Slides {
			if sl.ID == slide {
				out.Slide = &deckSlide{sl.ID, sl.Markdown()}
			}
		}
	}
	return out, nil
}

func slideIn(d *slidesfmt.Deck, id string) (int, *slidesfmt.Slide, error) {
	i := slices.IndexFunc(d.Slides, func(sl *slidesfmt.Slide) bool { return sl.ID == id })
	if i < 0 {
		return 0, nil, noSlide(id, d)
	}
	return i, d.Slides[i], nil
}

// slideTexts are the texts of a slide.
type slideTexts struct {
	Title      *string `json:"title,omitempty" jsonschema:"the title"`
	Body       *string `json:"body,omitempty" jsonschema:"the content (the subtitle on a slide of layout title), as Markdown"`
	Notes      *string `json:"notes,omitempty" jsonschema:"the speaker notes, as Markdown"`
	Background *string `json:"background,omitempty" jsonschema:"the background colour, like #ffffff; empty for the theme's"`
}

func (in slideTexts) apply(sl *slidesfmt.Slide) error {
	set := func(what string, text *string, roles ...string) error {
		if text == nil {
			return nil
		}
		if err := checkText(what, *text); err != nil {
			return err
		}
		for _, role := range roles {
			for _, e := range sl.Elements {
				if e.Role == role {
					e.Text = slidesfmt.ParseText(*text, role == "title")
					return nil
				}
			}
		}
		return fmt.Errorf("slide %s (layout %q) has no %s; its text boxes are: %s", sl.ID, sl.Layout, what, strings.Join(boxes(sl), ", "))
	}
	if err := set("title", in.Title, "title"); err != nil {
		return err
	}
	if err := set("body", in.Body, "body", "subtitle"); err != nil {
		return err
	}
	if in.Notes != nil {
		if err := checkText("notes", *in.Notes); err != nil {
			return err
		}
		sl.Notes = slidesfmt.ParseText(*in.Notes, false)
	}
	if in.Background != nil {
		sl.Background = *in.Background
	}
	return nil
}

func boxes(sl *slidesfmt.Slide) []string {
	out := []string{}
	for _, e := range sl.Elements {
		if e.Text != nil {
			out = append(out, e.Id)
		}
	}
	return out
}

// newSlide is a slide of a layout with its texts.
func newSlide(d *slidesfmt.Deck, id, layout string, texts slideTexts) (*slidesfmt.Slide, error) {
	if layout == "" {
		layout = "title-content"
	}
	if !slices.Contains(slides.Layouts, layout) {
		return nil, fmt.Errorf("unknown layout %q; there are %s", layout, strings.Join(slides.Layouts, ", "))
	}
	one := slides.NewDeck()
	one.Slides = []*slides.Slide{slides.NewSlide(id, layout, d.Width, d.Height)}
	made, err := slidesfmt.FromDeck(one)
	if err != nil {
		return nil, err
	}
	return made.Slides[0], texts.apply(made.Slides[0])
}

type addSlideIn struct {
	inDeck
	slideTexts
	Layout string  `json:"layout,omitempty" jsonschema:"title-content (default), title, section (only a title) or blank"`
	After  *string `json:"after,omitempty" jsonschema:"the id of the slide it comes after; empty for the start; left out for the end"`
}

func (s *Server) addSlide(_ context.Context, req *sdk.CallToolRequest, in addSlideIn) (*sdk.CallToolResult, deckOut, error) {
	out, err := s.changeDeck(req, in.inDeck, func(d *slidesfmt.Deck, now *slides.Deck) (string, error) {
		id := ""
		for n := len(now.Slides) + 1; id == ""; n++ {
			id = fmt.Sprintf("s%d", n)
			_, _, old := slideIn(d, id)
			if sl, _ := now.SlideByID(id); sl != nil || old == nil {
				id = ""
			}
		}
		sl, err := newSlide(d, id, in.Layout, in.slideTexts)
		if err != nil {
			return "", err
		}
		if in.After != nil {
			return id, insertAfter(d, sl, *in.After)
		}
		d.Slides = append(d.Slides, sl)
		return id, nil
	})
	return nil, out, err
}

func insertAfter(d *slidesfmt.Deck, sl *slidesfmt.Slide, after string) error {
	at := 0
	if after != "" {
		i, _, err := slideIn(d, after)
		if err != nil {
			return err
		}
		at = i + 1
	}
	d.Slides = slices.Insert(d.Slides, at, sl)
	return nil
}

type updateSlideIn struct {
	inDeck
	Slide string `json:"slide" jsonschema:"the slide's id"`
	slideTexts
	Texts  map[string]string `json:"texts,omitempty" jsonschema:"new texts of other text boxes and shapes, by the element's id, as Markdown"`
	Hidden *bool             `json:"hidden,omitempty" jsonschema:"leave the slide out when presenting"`
}

func (s *Server) updateSlide(_ context.Context, req *sdk.CallToolRequest, in updateSlideIn) (*sdk.CallToolResult, deckOut, error) {
	out, err := s.changeDeck(req, in.inDeck, func(d *slidesfmt.Deck, _ *slides.Deck) (string, error) {
		_, sl, err := slideIn(d, in.Slide)
		if err != nil {
			return "", err
		}
		if err := in.apply(sl); err != nil {
			return "", err
		}
		for id, text := range in.Texts {
			if err := checkText(id, text); err != nil {
				return "", err
			}
			i := slices.IndexFunc(sl.Elements, func(e *slidesfmt.Element) bool { return e.Id == id && e.Text != nil })
			if i < 0 {
				return "", fmt.Errorf("slide %s has no text box or shape %q; it has: %s", sl.ID, id, strings.Join(boxes(sl), ", "))
			}
			sl.Elements[i].Text = slidesfmt.ParseText(text, sl.Elements[i].Role == "title")
		}
		if in.Hidden != nil {
			sl.Hidden = *in.Hidden
		}
		return sl.ID, nil
	})
	return nil, out, err
}

type moveSlideIn struct {
	inDeck
	Slide string `json:"slide" jsonschema:"the slide's id"`
	After string `json:"after" jsonschema:"the id of the slide it comes after; empty for the start"`
}

func (s *Server) moveSlide(_ context.Context, req *sdk.CallToolRequest, in moveSlideIn) (*sdk.CallToolResult, deckOut, error) {
	out, err := s.changeDeck(req, in.inDeck, func(d *slidesfmt.Deck, _ *slides.Deck) (string, error) {
		i, sl, err := slideIn(d, in.Slide)
		if err != nil {
			return "", err
		}
		if in.After == in.Slide {
			return "", errors.New("a slide cannot come after itself")
		}
		d.Slides = slices.Delete(d.Slides, i, i+1)
		return "", insertAfter(d, sl, in.After)
	})
	return nil, out, err
}

type deleteSlideIn struct {
	inDeck
	Slide string `json:"slide" jsonschema:"the slide's id"`
}

func (s *Server) deleteSlide(_ context.Context, req *sdk.CallToolRequest, in deleteSlideIn) (*sdk.CallToolResult, deckOut, error) {
	out, err := s.changeDeck(req, in.inDeck, func(d *slidesfmt.Deck, now *slides.Deck) (string, error) {
		i, _, err := slideIn(d, in.Slide)
		if err != nil {
			return "", err
		}
		if len(d.Slides) == 1 || len(now.Slides) == 1 {
			return "", errors.New("a presentation needs a slide: add another one first")
		}
		d.Slides = slices.Delete(d.Slides, i, i+1)
		return "", nil
	})
	return nil, out, err
}

type setElementIn struct {
	inDeck
	Slide       string   `json:"slide" jsonschema:"the slide's id"`
	Element     string   `json:"element" jsonschema:"the element's id"`
	X           *float64 `json:"x,omitempty" jsonschema:"left edge in pixels"`
	Y           *float64 `json:"y,omitempty" jsonschema:"top edge in pixels"`
	W           *float64 `json:"w,omitempty" jsonschema:"width in pixels"`
	H           *float64 `json:"h,omitempty" jsonschema:"height in pixels"`
	Rot         *float64 `json:"rot,omitempty" jsonschema:"rotation in degrees, clockwise"`
	Fill        *string  `json:"fill,omitempty" jsonschema:"fill colour of a shape"`
	Stroke      *string  `json:"stroke,omitempty" jsonschema:"line colour"`
	StrokeWidth *float64 `json:"strokeWidth,omitempty" jsonschema:"line width in pixels"`
	FontSize    *float64 `json:"fontSize,omitempty" jsonschema:"text size in pixels"`
	Color       *string  `json:"color,omitempty" jsonschema:"text colour"`
	Font        *string  `json:"font,omitempty" jsonschema:"font name"`
	Align       *string  `json:"align,omitempty" jsonschema:"left, center, right or justify"`
	VAlign      *string  `json:"valign,omitempty" jsonschema:"top, middle or bottom"`
	Alt         *string  `json:"alt,omitempty" jsonschema:"description of an image"`
}

func (s *Server) setElement(_ context.Context, req *sdk.CallToolRequest, in setElementIn) (*sdk.CallToolResult, deckOut, error) {
	out, err := s.changeDeck(req, in.inDeck, func(d *slidesfmt.Deck, _ *slides.Deck) (string, error) {
		_, sl, err := slideIn(d, in.Slide)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(sl.Elements, func(e *slidesfmt.Element) bool { return e.Id == in.Element })
		if i < 0 {
			have := []string{}
			for _, e := range sl.Elements {
				have = append(have, e.Id)
			}
			return "", fmt.Errorf("slide %s has no element %q; it has: %s", sl.ID, in.Element, strings.Join(have, ", "))
		}
		e := sl.Elements[i]
		for to, v := range map[*float64]*float64{&e.X: in.X, &e.Y: in.Y, &e.W: in.W, &e.H: in.H, &e.Rot: in.Rot,
			&e.StrokeWidth: in.StrokeWidth, &e.FontSize: in.FontSize} {
			if v != nil {
				*to = *v
			}
		}
		for to, v := range map[*string]*string{&e.Fill: in.Fill, &e.Stroke: in.Stroke, &e.Color: in.Color, &e.Font: in.Font,
			&e.Align: in.Align, &e.VAlign: in.VAlign, &e.Alt: in.Alt} {
			if v != nil {
				*to = *v
			}
		}
		return sl.ID, nil
	})
	return nil, out, err
}

// ── create_deck ──

type newSlideIn struct {
	slideTexts
	Layout string `json:"layout,omitempty" jsonschema:"title-content (default), title, section (only a title) or blank"`
}

type createDeckIn struct {
	Pad    string       `json:"pad" jsonschema:"the new presentation's id"`
	Title  string       `json:"title,omitempty" jsonschema:"its title; also on the title slide when no slides are given"`
	Slides []newSlideIn `json:"slides,omitempty" jsonschema:"its slides, usually starting with one of layout title"`
}

func (s *Server) createDeck(_ context.Context, req *sdk.CallToolRequest, in createDeckIn) (*sdk.CallToolResult, readDeckOut, error) {
	var out readDeckOut
	use, err := useOf(req)
	if err != nil {
		return nil, out, err
	}
	id, err := s.padID(use, in.Pad, accounts.ScopePadCreate)
	if err != nil {
		return nil, out, err
	}
	if strings.Contains(id, "$") {
		return nil, out, errors.New("create_deck cannot create group pads")
	}
	if !s.store.PadManager.IsValidPadId(id) {
		return nil, out, fmt.Errorf("invalid pad id %q", in.Pad)
	}
	if len(in.Slides) > slides.MaxSlides {
		return nil, out, fmt.Errorf("more than %d slides", slides.MaxSlides)
	}

	// Everything is checked before the pad is made.
	base := slides.NewDeck()
	want, err := slidesfmt.FromDeck(base)
	if err != nil {
		return nil, out, err
	}
	want.Title = in.Title
	if len(in.Slides) > 0 {
		want.Slides = nil
	} else if in.Title != "" {
		if err := (slideTexts{Title: &in.Title}).apply(want.Slides[0]); err != nil {
			return nil, out, err
		}
	}
	for i, sl := range in.Slides {
		made, err := newSlide(want, fmt.Sprintf("s%d", i+1), sl.Layout, sl.slideTexts)
		if err != nil {
			return nil, out, fmt.Errorf("slide %d: %w", i+1, err)
		}
		want.Slides = append(want.Slides, made)
	}
	author, err := s.authorOf(use)
	if err != nil {
		return nil, out, err
	}
	doc := slides.NewDocument(base.Clone())
	ops, _, err := slidesfmt.Merge(doc, base, 0, want, author, rand.Text())
	if err != nil {
		return nil, out, err
	}

	unlock, err := s.store.PadManager.LockPad(id)
	if err != nil {
		return nil, out, err
	}
	defer unlock()
	if exists, err := s.store.PadManager.DoesPadExist(id); err != nil {
		return nil, out, err
	} else if *exists {
		return nil, out, fmt.Errorf("pad %q already exists", id)
	}
	if _, err := s.store.PadManager.GetTypedPad(id, "slides", &author); err != nil {
		return nil, out, err
	}
	if err := slidesio.Store(s.store, id, author, ops); err != nil {
		return nil, out, errors.New("the presentation was created, but not everything could be stored: read it")
	}
	deck, err := slidesfmt.FromDeck(doc.Deck())
	if err != nil {
		return nil, out, err
	}
	files, err := slidesfmt.Write(doc.Deck(), func(hash string) string { return hash })
	if err != nil {
		return nil, out, err
	}
	revision, err := s.revision(id, doc.Head())
	if err != nil {
		return nil, out, err
	}
	out = readDeckOut{Pad: id, Revision: revision, Deck: files[slidesfmt.DeckFile], Slides: []deckSlide{}}
	for _, sl := range deck.Slides {
		out.Slides = append(out.Slides, deckSlide{sl.ID, sl.Markdown()})
	}
	return nil, out, nil
}
