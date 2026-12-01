// Package slides is the model of the presentation document type: a deck of
// slides holding positioned elements (text boxes, shapes, images, lines).
//
// Everything structural (slides, elements, their properties) is changed by
// ops that the server orders totally; a property is last-writer-wins. The
// text of a text box or shape, and the speaker notes, are attributed texts
// changed by Etherpad changesets, so several people can type in the same box
// at once and nothing is lost (transform.go).
package slides

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/utils"
)

// Deck is one presentation.
type Deck struct {
	Title string `json:"title,omitempty"`
	// Width and Height of a slide in px (16:9 is 1920x1080).
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Theme  Theme    `json:"theme"`
	Slides []*Slide `json:"slides"`
	// Pool holds the text attributes of all texts in the deck.
	Pool apool.APool `json:"-"`
}

// Theme is the deck-wide look.
type Theme struct {
	Background string `json:"background,omitempty"`
	TextColor  string `json:"textColor,omitempty"`
	Accent     string `json:"accent,omitempty"`
	Font       string `json:"font,omitempty"`
}

// Slide is one slide; Elements are in z-order, bottom first.
type Slide struct {
	Id         string      `json:"id"`
	Layout     string      `json:"layout,omitempty"`
	Background string      `json:"background,omitempty"`
	Hidden     bool        `json:"hidden,omitempty"`
	Notes      apool.AText `json:"notes"`
	Elements   []*Element  `json:"elements"`
}

// ElementType is what an element is.
type ElementType string

const (
	TypeText  ElementType = "text"
	TypeShape ElementType = "shape"
	TypeImage ElementType = "image"
	TypeLine  ElementType = "line"
)

// Element is one thing on a slide. Text and shapes carry Text.
type Element struct {
	Id   string      `json:"id"`
	Type ElementType `json:"type"`
	// Frame in slide px; Rot in degrees, clockwise.
	X   float64 `json:"x"`
	Y   float64 `json:"y"`
	W   float64 `json:"w"`
	H   float64 `json:"h"`
	Rot float64 `json:"rot,omitempty"`

	// Shape: one of Shapes. Lines use "line" or "arrow".
	Shape       string  `json:"shape,omitempty"`
	Fill        string  `json:"fill,omitempty"`
	Stroke      string  `json:"stroke,omitempty"`
	StrokeWidth float64 `json:"strokeWidth,omitempty"`

	// Text (text and shape elements).
	Text     *apool.AText `json:"text,omitempty"`
	FontSize float64      `json:"fontSize,omitempty"` // px; 0: theme default
	Color    string       `json:"color,omitempty"`
	Font     string       `json:"font,omitempty"`
	Align    string       `json:"align,omitempty"`  // left, center, right, justify
	VAlign   string       `json:"valign,omitempty"` // top, middle, bottom
	// Role marks a layout placeholder ("title", "subtitle", "body").
	Role string `json:"role,omitempty"`

	// Image: the asset (sha256 of its bytes) and its alt text.
	Asset string `json:"asset,omitempty"`
	Alt   string `json:"alt,omitempty"`
}

// Shapes are the shape kinds the editor draws and pptx knows.
var Shapes = []string{"rect", "roundRect", "ellipse", "triangle", "diamond", "rightArrow", "leftArrow", "star5", "callout"}

// Line kinds.
var lineShapes = []string{"line", "arrow"}

// Limits keep a deck small enough to load and render.
const (
	MaxSlides     = 500
	MaxElements   = 500
	MaxTextLen    = 100_000
	MaxCoord      = 100_000.0
	MaxNameLen    = 200
	DefaultWidth  = 1920
	DefaultHeight = 1080
)

var (
	idRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	colorRe = regexp.MustCompile(`^(#[0-9a-fA-F]{3}|#[0-9a-fA-F]{4}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{8}|transparent)$`)
	fontRe  = regexp.MustCompile(`^[A-Za-z0-9 ,'-]{1,64}$`)
	assetRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// EmptyText is the text of a new, empty box (an attributed text always ends
// with a newline).
func EmptyText() apool.AText { return changeset.MakeAText("\n", nil) }

// NewDeck is an empty 16:9 deck with one title slide.
func NewDeck() *Deck {
	d := &Deck{Width: DefaultWidth, Height: DefaultHeight, Pool: apool.NewAPool()}
	d.Slides = []*Slide{NewSlide("s1", "title", d.Width, d.Height)}
	return d
}

// NewSlide is a slide of the given layout with its placeholders.
func NewSlide(id, layout string, width, height int) *Slide {
	s := &Slide{Id: id, Layout: layout, Notes: EmptyText(), Elements: []*Element{}}
	w, h := float64(width), float64(height)
	// Element ids only need to be unique within their slide, so the
	// placeholders are simply named after their role.
	box := func(name, role string, x, y, bw, bh, size float64, align string) *Element {
		t := EmptyText()
		return &Element{Id: name, Type: TypeText, X: x, Y: y, W: bw, H: bh,
			Text: &t, FontSize: size, Align: align, VAlign: "middle", Role: role}
	}
	switch layout {
	case "title":
		s.Elements = append(s.Elements,
			box("title", "title", w*0.1, h*0.3, w*0.8, h*0.2, 80, "center"),
			box("subtitle", "subtitle", w*0.1, h*0.52, w*0.8, h*0.12, 40, "center"))
	case "title-content":
		title := box("title", "title", w*0.06, h*0.06, w*0.88, h*0.14, 60, "left")
		body := box("body", "body", w*0.06, h*0.24, w*0.88, h*0.66, 36, "left")
		body.VAlign = "top"
		s.Elements = append(s.Elements, title, body)
	case "section":
		s.Elements = append(s.Elements, box("title", "title", w*0.1, h*0.4, w*0.8, h*0.2, 72, "left"))
	}
	return s
}

// Layouts are the slide layouts NewSlide knows ("blank" has no placeholders).
var Layouts = []string{"blank", "title", "title-content", "section"}

// SlideByID finds a slide and its index.
func (d *Deck) SlideByID(id string) (*Slide, int) {
	for i, s := range d.Slides {
		if s.Id == id {
			return s, i
		}
	}
	return nil, -1
}

// ElementByID finds an element of the slide and its index.
func (s *Slide) ElementByID(id string) (*Element, int) {
	for i, e := range s.Elements {
		if e.Id == id {
			return e, i
		}
	}
	return nil, -1
}

// hasText reports whether elements of type t carry text.
func hasText(t ElementType) bool { return t == TypeText || t == TypeShape }

func validColor(c string) bool { return c == "" || colorRe.MatchString(c) }

func finite(v float64) bool { return v == v && v < MaxCoord && v > -MaxCoord }

// Validate checks an element as it is added (all of it) or replaced.
func (e *Element) Validate() error {
	if !idRe.MatchString(e.Id) {
		return fmt.Errorf("element id %q invalid", e.Id)
	}
	switch e.Type {
	case TypeText, TypeImage:
	case TypeShape:
		if !slices.Contains(Shapes, e.Shape) {
			return fmt.Errorf("element %s: unknown shape %q", e.Id, e.Shape)
		}
	case TypeLine:
		if !slices.Contains(lineShapes, e.Shape) {
			return fmt.Errorf("element %s: unknown line %q", e.Id, e.Shape)
		}
	default:
		return fmt.Errorf("element %s: unknown type %q", e.Id, e.Type)
	}
	for _, v := range []float64{e.X, e.Y, e.W, e.H, e.Rot, e.StrokeWidth, e.FontSize} {
		if !finite(v) {
			return fmt.Errorf("element %s: number out of range", e.Id)
		}
	}
	if e.W < 0 || e.H < 0 || e.StrokeWidth < 0 || e.FontSize < 0 || e.FontSize > 1000 {
		return fmt.Errorf("element %s: negative or too large size", e.Id)
	}
	if err := checkStyle(e.Fill, e.Stroke, e.Color, e.Font, e.Align, e.VAlign); err != nil {
		return fmt.Errorf("element %s: %w", e.Id, err)
	}
	if e.Role != "" && !slices.Contains([]string{"title", "subtitle", "body"}, e.Role) {
		return fmt.Errorf("element %s: unknown role %q", e.Id, e.Role)
	}
	if hasText(e.Type) {
		if e.Text == nil {
			return fmt.Errorf("element %s: text missing", e.Id)
		}
		if err := checkAText(*e.Text); err != nil {
			return fmt.Errorf("element %s: %w", e.Id, err)
		}
	} else if e.Text != nil {
		return fmt.Errorf("element %s: %s has no text", e.Id, e.Type)
	}
	if e.Type == TypeImage {
		if !assetRe.MatchString(e.Asset) {
			return fmt.Errorf("element %s: asset %q invalid", e.Id, e.Asset)
		}
	} else if e.Asset != "" {
		return fmt.Errorf("element %s: only images have an asset", e.Id)
	}
	if len(e.Alt) > 1000 {
		return fmt.Errorf("element %s: alt text too long", e.Id)
	}
	return nil
}

func checkStyle(fill, stroke, color, font, align, valign string) error {
	for _, c := range []string{fill, stroke, color} {
		if !validColor(c) {
			return fmt.Errorf("color %q invalid", c)
		}
	}
	if font != "" && !fontRe.MatchString(font) {
		return fmt.Errorf("font %q invalid", font)
	}
	if align != "" && !slices.Contains([]string{"left", "center", "right", "justify"}, align) {
		return fmt.Errorf("align %q invalid", align)
	}
	if valign != "" && !slices.Contains([]string{"top", "middle", "bottom"}, valign) {
		return fmt.Errorf("valign %q invalid", valign)
	}
	return nil
}

// checkAText checks the shape of an attributed text (not its attributes'
// meaning): it ends with a newline, and its attribution walks the text run by
// run with the right character and newline counts, as changesets expect.
func checkAText(t apool.AText) error {
	if len(t.Text) == 0 || t.Text[len(t.Text)-1] != '\n' {
		return fmt.Errorf("text must end with a newline")
	}
	total := utils.RuneCount(t.Text)
	if total > MaxTextLen {
		return fmt.Errorf("text too long")
	}
	ops, err := changeset.DeserializeOps(t.Attribs)
	if err != nil {
		return fmt.Errorf("attribs: %w", err)
	}
	rest := t.Text
	covered := 0
	for _, op := range *ops {
		if op.OpCode != "+" {
			return fmt.Errorf("attribs: only inserts allowed")
		}
		if op.Chars <= 0 || op.Chars > total-covered || op.Lines < 0 {
			return fmt.Errorf("attribs: run of %d chars does not fit", op.Chars)
		}
		cut := utils.RuneByteOffset(rest, op.Chars)
		run := rest[:cut]
		rest = rest[cut:]
		covered += op.Chars
		if n := strings.Count(run, "\n"); n != op.Lines {
			return fmt.Errorf("attribs: run has %d newlines, says %d", n, op.Lines)
		}
		if op.Lines > 0 && run[len(run)-1] != '\n' {
			return fmt.Errorf("attribs: a multi-line run must end with a newline")
		}
	}
	if covered != total {
		return fmt.Errorf("attribs cover %d of %d chars", covered, total)
	}
	return nil
}

// Validate checks the slide as it is added.
func (s *Slide) Validate() error {
	if !idRe.MatchString(s.Id) {
		return fmt.Errorf("slide id %q invalid", s.Id)
	}
	if s.Layout != "" && !slices.Contains(Layouts, s.Layout) {
		return fmt.Errorf("slide %s: unknown layout %q", s.Id, s.Layout)
	}
	if !validColor(s.Background) {
		return fmt.Errorf("slide %s: background %q invalid", s.Id, s.Background)
	}
	if err := checkAText(s.Notes); err != nil {
		return fmt.Errorf("slide %s notes: %w", s.Id, err)
	}
	if len(s.Elements) > MaxElements {
		return fmt.Errorf("slide %s: too many elements", s.Id)
	}
	seen := map[string]bool{}
	for _, e := range s.Elements {
		if e == nil {
			return fmt.Errorf("slide %s: empty element", s.Id)
		}
		if seen[e.Id] {
			return fmt.Errorf("slide %s: element %s twice", s.Id, e.Id)
		}
		seen[e.Id] = true
		if err := e.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Clone is a deep copy (texts are values, so copying the structs suffices).
func (e *Element) Clone() *Element {
	c := *e
	if e.Text != nil {
		t := *e.Text
		c.Text = &t
	}
	return &c
}

// Clone is a deep copy of the slide.
func (s *Slide) Clone() *Slide {
	c := *s
	c.Elements = make([]*Element, len(s.Elements))
	for i, e := range s.Elements {
		c.Elements[i] = e.Clone()
	}
	return &c
}
