package slides

import (
	"fmt"
	"slices"

	"github.com/ether/etherpad-go/lib/apool"
)

// OpType says what an op does.
type OpType string

const (
	// Deck.
	OpSetDeck OpType = "setDeck" // DeckPatch
	// Slides.
	OpAddSlide    OpType = "addSlide" // SlideData at Index
	OpDeleteSlide OpType = "deleteSlide"
	OpMoveSlide   OpType = "moveSlide" // to Index
	OpSetSlide    OpType = "setSlide"  // SlidePatch
	// Elements of Slide.
	OpAddElement    OpType = "addElement" // ElementData at Index (z-order)
	OpDeleteElement OpType = "deleteElement"
	OpMoveElement   OpType = "moveElement" // to Index (z-order)
	OpSetElement    OpType = "setElement"  // ElementPatch
	// Text: Changeset on the text of Element, or on the slide's notes when
	// Element is "" .
	OpText OpType = "text"
)

// Op is one change of a deck. BaseRev is the revision the client composed it
// against; the server rebases it past everything applied since (Submit).
type Op struct {
	Type    OpType `json:"type"`
	BaseRev int    `json:"baseRev"`
	// Cid is the client's id for the op, so a resent op is not applied twice.
	Cid string `json:"cid,omitempty"`

	Slide   string `json:"slide,omitempty"`
	Element string `json:"element,omitempty"`
	Index   int    `json:"index,omitempty"`

	SlideData   *Slide        `json:"slideData,omitempty"`
	ElementData *Element      `json:"elementData,omitempty"`
	Deck        *DeckPatch    `json:"deck,omitempty"`
	SlideProps  *SlidePatch   `json:"slideProps,omitempty"`
	Props       *ElementPatch `json:"props,omitempty"`

	// Changeset on the target text.
	Changeset string `json:"changeset,omitempty"`
	// Pool: the text attributes the op uses (Changeset, texts of SlideData
	// or ElementData), by number. Senders use their own numbering; Submit
	// moves the op into the deck's (Intern), and the stored op carries the
	// deck numbers, so replaying the log rebuilds the pool.
	Pool PoolEntries `json:"pool,omitempty"`

	// Noop: the op lost its target to an earlier op (e.g. text of a deleted
	// element). It stays in the log so revisions keep counting.
	Noop bool `json:"noop,omitempty"`
}

// DeckPatch sets deck properties; nil fields stay.
type DeckPatch struct {
	Title  *string     `json:"title,omitempty"`
	Width  *int        `json:"width,omitempty"`
	Height *int        `json:"height,omitempty"`
	Theme  *ThemePatch `json:"theme,omitempty"`
}

// ThemePatch sets theme properties, each its own register; nil stays, ""
// clears.
type ThemePatch struct {
	Background *string `json:"background,omitempty"`
	TextColor  *string `json:"textColor,omitempty"`
	Accent     *string `json:"accent,omitempty"`
	Font       *string `json:"font,omitempty"`
}

func (p *ThemePatch) apply(t *Theme) {
	for _, f := range []struct {
		dst *string
		v   *string
	}{{&t.Background, p.Background}, {&t.TextColor, p.TextColor}, {&t.Accent, p.Accent}, {&t.Font, p.Font}} {
		if f.v != nil {
			*f.dst = *f.v
		}
	}
}

func (p *ThemePatch) validate() error {
	str := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	return checkStyle(str(p.Background), str(p.TextColor), str(p.Accent), str(p.Font), "", "")
}

// SlidePatch sets slide properties; nil fields stay.
type SlidePatch struct {
	Layout     *string `json:"layout,omitempty"`
	Background *string `json:"background,omitempty"`
	Hidden     *bool   `json:"hidden,omitempty"`
}

// ElementPatch sets element properties; nil fields stay. Each field is its
// own last-writer-wins register, so moving a box and recolouring it at the
// same time both stick.
type ElementPatch struct {
	X           *float64 `json:"x,omitempty"`
	Y           *float64 `json:"y,omitempty"`
	W           *float64 `json:"w,omitempty"`
	H           *float64 `json:"h,omitempty"`
	Rot         *float64 `json:"rot,omitempty"`
	Shape       *string  `json:"shape,omitempty"`
	Fill        *string  `json:"fill,omitempty"`
	Stroke      *string  `json:"stroke,omitempty"`
	StrokeWidth *float64 `json:"strokeWidth,omitempty"`
	FontSize    *float64 `json:"fontSize,omitempty"`
	Color       *string  `json:"color,omitempty"`
	Font        *string  `json:"font,omitempty"`
	Align       *string  `json:"align,omitempty"`
	VAlign      *string  `json:"valign,omitempty"`
	Asset       *string  `json:"asset,omitempty"`
	Alt         *string  `json:"alt,omitempty"`
}

// Validate checks the op's own shape; whether its target exists is decided
// when it is applied.
func (op Op) Validate() error {
	if op.Noop {
		return nil
	}
	needSlide := func() error {
		if !idRe.MatchString(op.Slide) {
			return fmt.Errorf("%s: slide id %q invalid", op.Type, op.Slide)
		}
		return nil
	}
	needElement := func() error {
		if err := needSlide(); err != nil {
			return err
		}
		if !idRe.MatchString(op.Element) {
			return fmt.Errorf("%s: element id %q invalid", op.Type, op.Element)
		}
		return nil
	}
	switch op.Type {
	case OpSetDeck:
		if op.Deck == nil {
			return fmt.Errorf("setDeck: deck missing")
		}
		p := op.Deck
		if p.Title != nil && len(*p.Title) > MaxNameLen {
			return fmt.Errorf("setDeck: title too long")
		}
		for _, v := range []*int{p.Width, p.Height} {
			if v != nil && (*v < 100 || *v > 10000) {
				return fmt.Errorf("setDeck: size out of range")
			}
		}
		if p.Theme != nil {
			if err := p.Theme.validate(); err != nil {
				return fmt.Errorf("setDeck: %w", err)
			}
		}
		return nil
	case OpAddSlide:
		if err := needSlide(); err != nil {
			return err
		}
		if op.SlideData == nil || op.SlideData.Id != op.Slide {
			return fmt.Errorf("addSlide: slide data missing or for another id")
		}
		if op.Index < 0 {
			return fmt.Errorf("addSlide: negative index")
		}
		return op.SlideData.Validate()
	case OpDeleteSlide:
		return needSlide()
	case OpMoveSlide:
		if op.Index < 0 {
			return fmt.Errorf("moveSlide: negative index")
		}
		return needSlide()
	case OpSetSlide:
		if err := needSlide(); err != nil {
			return err
		}
		p := op.SlideProps
		if p == nil {
			return fmt.Errorf("setSlide: props missing")
		}
		if p.Layout != nil && *p.Layout != "" && !slices.Contains(Layouts, *p.Layout) {
			return fmt.Errorf("setSlide: unknown layout %q", *p.Layout)
		}
		if p.Background != nil && !validColor(*p.Background) {
			return fmt.Errorf("setSlide: background %q invalid", *p.Background)
		}
		return nil
	case OpAddElement:
		if err := needElement(); err != nil {
			return err
		}
		if op.ElementData == nil || op.ElementData.Id != op.Element {
			return fmt.Errorf("addElement: element data missing or for another id")
		}
		if op.Index < 0 {
			return fmt.Errorf("addElement: negative index")
		}
		return op.ElementData.Validate()
	case OpDeleteElement:
		return needElement()
	case OpMoveElement:
		if op.Index < 0 {
			return fmt.Errorf("moveElement: negative index")
		}
		return needElement()
	case OpSetElement:
		if err := needElement(); err != nil {
			return err
		}
		if op.Props == nil {
			return fmt.Errorf("setElement: props missing")
		}
		return nil // checked against the element in Apply
	case OpText:
		if err := needSlide(); err != nil {
			return err
		}
		if op.Element != "" && !idRe.MatchString(op.Element) {
			return fmt.Errorf("text: element id %q invalid", op.Element)
		}
		if op.Changeset == "" {
			return fmt.Errorf("text: changeset missing")
		}
		return nil
	}
	return fmt.Errorf("unknown op type %q", op.Type)
}

// patched returns e with p applied, without changing e.
func (p *ElementPatch) patched(e *Element) *Element {
	c := e.Clone()
	setF := func(dst *float64, v *float64) {
		if v != nil {
			*dst = *v
		}
	}
	setS := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	setF(&c.X, p.X)
	setF(&c.Y, p.Y)
	setF(&c.W, p.W)
	setF(&c.H, p.H)
	setF(&c.Rot, p.Rot)
	setS(&c.Shape, p.Shape)
	setS(&c.Fill, p.Fill)
	setS(&c.Stroke, p.Stroke)
	setF(&c.StrokeWidth, p.StrokeWidth)
	setF(&c.FontSize, p.FontSize)
	setS(&c.Color, p.Color)
	setS(&c.Font, p.Font)
	setS(&c.Align, p.Align)
	setS(&c.VAlign, p.VAlign)
	setS(&c.Asset, p.Asset)
	setS(&c.Alt, p.Alt)
	return c
}

// textOf is the text an OpText targets, nil if it has none (anymore).
func (d *Deck) textOf(slide, element string) *apool.AText {
	s, _ := d.SlideByID(slide)
	if s == nil {
		return nil
	}
	if element == "" {
		return &s.Notes
	}
	e, _ := s.ElementByID(element)
	if e == nil {
		return nil
	}
	return e.Text
}
