// Package slidesfmt writes a presentation as a folder of text files for Git,
// and turns a changed folder back into ops:
//
//	deck.yaml          title, size, theme, the order of the slides
//	slides/01-s1.md    a slide: its elements in the front matter, then the
//	                   texts as Markdown, each under its element's id
//	assets/<sha256>.png
//
// The same presentation always gives the same files.
package slidesfmt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ether/etherpad-go/lib/slides"
	"go.yaml.in/yaml/v3"
)

const (
	// Format is what deck.yaml calls the format.
	Format   = "etherpad-slides/1"
	DeckFile = "deck.yaml"
	SlideDir = "slides"
	AssetDir = "assets"
)

// Folder holds the text files of a presentation by their path (with "/").
type Folder map[string]string

// Deck is a presentation as the folder tells it.
type Deck struct {
	Title         string
	Width, Height int
	Theme         slides.Theme
	Slides        []*Slide
}

// Slide is one slide; nil Notes: the file does not say.
type Slide struct {
	ID         string
	Layout     string
	Background string
	Hidden     bool
	Notes      Text
	Elements   []*Element
}

// Element has the properties of a slides.Element, whose Text is nil here.
type Element struct {
	slides.Element
	Text Text // nil: none, or the file does not say
}

func hasText(t slides.ElementType) bool { return t == slides.TypeText || t == slides.TypeShape }

func round(v float64) float64 {
	v = math.Round(v*100) / 100
	if v == 0 {
		return 0 // not -0
	}
	return v
}

// FromDeck is a deck as its folder would tell it.
func FromDeck(d *slides.Deck) (*Deck, error) {
	out := &Deck{Title: d.Title, Width: d.Width, Height: d.Height, Theme: d.Theme}
	for _, s := range d.Slides {
		fs := &Slide{ID: s.Id, Layout: s.Layout, Background: s.Background, Hidden: s.Hidden}
		var err error
		if fs.Notes, _, err = textOf(s.Notes, &d.Pool); err != nil {
			return nil, fmt.Errorf("slide %s: notes: %w", s.Id, err)
		}
		for _, e := range s.Elements {
			fe := &Element{Element: *e}
			fe.Element.Text = nil
			for _, v := range []*float64{&fe.X, &fe.Y, &fe.W, &fe.H, &fe.Rot, &fe.StrokeWidth, &fe.FontSize} {
				*v = round(*v)
			}
			if e.Text != nil {
				if fe.Text, _, err = textOf(*e.Text, &d.Pool); err != nil {
					return nil, fmt.Errorf("slide %s: %s: %w", s.Id, e.Id, err)
				}
			}
			fs.Elements = append(fs.Elements, fe)
		}
		out.Slides = append(out.Slides, fs)
	}
	return out, nil
}

// --- writing ------------------------------------------------------------------

// Write gives the files of a deck. asset names the file of an image.
func Write(deck *slides.Deck, asset func(hash string) string) (Folder, error) {
	d, err := FromDeck(deck)
	if err != nil {
		return nil, err
	}
	out := Folder{}
	var b strings.Builder
	fmt.Fprintf(&b, "format: %s\ntitle: %s\nsize: [%d, %d]\n", Format, quoted(d.Title), d.Width, d.Height)
	var theme strings.Builder
	for _, f := range [][2]string{{"background", d.Theme.Background}, {"textColor", d.Theme.TextColor}, {"accent", d.Theme.Accent}, {"font", d.Theme.Font}} {
		if f[1] != "" {
			fmt.Fprintf(&theme, "  %s: %s\n", f[0], quoted(f[1]))
		}
	}
	if theme.Len() > 0 {
		b.WriteString("theme:\n" + theme.String())
	}
	b.WriteString("slides:\n")
	digits := max(2, len(strconv.Itoa(len(d.Slides))))
	for i, s := range d.Slides {
		fmt.Fprintf(&b, "  - %s\n", quoted(s.ID))
		out[fmt.Sprintf("%s/%0*d-%s.md", SlideDir, digits, i+1, s.ID)] = s.write(asset)
	}
	out[DeckFile] = b.String()
	return out, nil
}

var (
	plainRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	yamlWord = regexp.MustCompile(`(?i)^(true|false|null|yes|no|on|off|y|n)$`)
)

// quoted writes a string for YAML, in quotes unless it is a plain word.
func quoted(s string) string {
	if plainRe.MatchString(s) && !yamlWord.MatchString(s) {
		return s
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b) // a JSON string is one of YAML
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	// YAML does not take a DEL or C1 character as it is.
	var out strings.Builder
	for _, r := range strings.TrimSuffix(b.String(), "\n") {
		if r >= 0x7f && r < 0xa0 || r == 0xfeff || r == 0xfffe || r == 0xffff {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// Markdown writes the slide as its file, with the images by their hashes.
func (s *Slide) Markdown() string { return s.write(func(hash string) string { return hash }) }

// ParseText reads the Markdown of a text; that of a title may be a heading.
func ParseText(markdown string, title bool) Text {
	return parseText(strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n"), title)
}

func (s *Slide) write(asset func(string) string) string {
	var b strings.Builder
	b.WriteString("---\nid: " + quoted(s.ID) + "\n")
	if s.Layout != "" {
		b.WriteString("layout: " + quoted(s.Layout) + "\n")
	}
	if s.Background != "" {
		b.WriteString("background: " + quoted(s.Background) + "\n")
	}
	if s.Hidden {
		b.WriteString("hidden: true\n")
	}
	if len(s.Elements) > 0 {
		b.WriteString("elements:\n")
	}
	for _, e := range s.Elements {
		b.WriteString("  - {" + strings.Join(e.fields(asset), ", ") + "}\n")
	}
	b.WriteString("---\n")
	section := func(name string, t Text, title bool) {
		b.WriteString("\n<!-- " + name + " -->\n")
		for _, l := range t.markdown(title) {
			b.WriteString(l + "\n")
		}
	}
	for _, e := range s.Elements {
		if hasText(e.Type) {
			name := e.Id
			if name == notesSection {
				name = "#" + name
			}
			section(name, e.Text, e.Role == "title")
		}
	}
	section(notesSection, s.Notes, false)
	return b.String()
}

func (e *Element) fields(asset func(string) string) []string {
	out := []string{"id: " + quoted(e.Id), "type: " + quoted(string(e.Type))}
	str := func(key, v string) {
		if v != "" {
			out = append(out, key+": "+quoted(v))
		}
	}
	num := func(key string, v float64, always bool) {
		if v != 0 || always {
			out = append(out, key+": "+strconv.FormatFloat(v, 'f', -1, 64))
		}
	}
	str("shape", e.Shape)
	num("x", e.X, true)
	num("y", e.Y, true)
	num("w", e.W, true)
	num("h", e.H, true)
	num("rot", e.Rot, false)
	str("fill", e.Fill)
	str("stroke", e.Stroke)
	num("strokeWidth", e.StrokeWidth, false)
	num("fontSize", e.FontSize, false)
	str("color", e.Color)
	str("font", e.Font)
	str("align", e.Align)
	str("valign", e.VAlign)
	str("role", e.Role)
	if e.Asset != "" {
		str("asset", asset(e.Asset))
	}
	str("alt", e.Alt)
	return out
}

// --- reading ------------------------------------------------------------------

const notesSection = "notes"

var (
	sectionRe = regexp.MustCompile(`^<!-- (#?)([A-Za-z0-9_-]{1,64}) -->$`)
	hashRe    = regexp.MustCompile(`^([0-9a-f]{64})(\.[a-z]+)?$`)
)

type deckYAML struct {
	Format string    `yaml:"format"`
	Title  string    `yaml:"title"`
	Size   []int     `yaml:"size"`
	Theme  themeYAML `yaml:"theme"`
	Slides []string  `yaml:"slides"`
}

type themeYAML struct {
	Background string `yaml:"background"`
	TextColor  string `yaml:"textColor"`
	Accent     string `yaml:"accent"`
	Font       string `yaml:"font"`
}

type slideYAML struct {
	ID         string        `yaml:"id"`
	Layout     string        `yaml:"layout"`
	Background string        `yaml:"background"`
	Hidden     bool          `yaml:"hidden"`
	Elements   []elementYAML `yaml:"elements"`
}

type elementYAML struct {
	ID          string  `yaml:"id"`
	Type        string  `yaml:"type"`
	Shape       string  `yaml:"shape"`
	X           float64 `yaml:"x"`
	Y           float64 `yaml:"y"`
	W           float64 `yaml:"w"`
	H           float64 `yaml:"h"`
	Rot         float64 `yaml:"rot"`
	Fill        string  `yaml:"fill"`
	Stroke      string  `yaml:"stroke"`
	StrokeWidth float64 `yaml:"strokeWidth"`
	FontSize    float64 `yaml:"fontSize"`
	Color       string  `yaml:"color"`
	Font        string  `yaml:"font"`
	Align       string  `yaml:"align"`
	VAlign      string  `yaml:"valign"`
	Role        string  `yaml:"role"`
	Asset       string  `yaml:"asset"`
	Alt         string  `yaml:"alt"`
}

// readYAML reads a document strictly: an unknown or empty field is a typo.
func readYAML(src string, into any) error {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(src), &node); err != nil {
		return err
	}
	if err := noNulls(&node, 0); err != nil {
		return err
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func noNulls(n *yaml.Node, depth int) error {
	if n.Kind == yaml.AliasNode {
		return fmt.Errorf("line %d: aliases are not supported", n.Line)
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 1 && c.Kind == yaml.ScalarNode && c.Tag == "!!null" {
			return fmt.Errorf("line %d: %s has no value (a colour needs quotes: \"#ff0000\")", n.Content[i-1].Line, n.Content[i-1].Value)
		}
		if err := noNulls(c, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// Read reads a folder. asset gives the hash of a file in assets/ by its name;
// names that are a hash are known without it.
func Read(f Folder, asset func(name string) (string, bool)) (*Deck, error) {
	src, ok := f[DeckFile]
	if !ok {
		return nil, fmt.Errorf("%s is missing", DeckFile)
	}
	var dy deckYAML
	if err := readYAML(src, &dy); err != nil {
		return nil, fmt.Errorf("%s: %w", DeckFile, err)
	}
	if dy.Format != Format {
		return nil, fmt.Errorf("%s: format is %q, this version reads %q", DeckFile, dy.Format, Format)
	}
	if len(dy.Size) != 2 {
		return nil, fmt.Errorf("%s: size needs a width and a height", DeckFile)
	}
	d := &Deck{Title: dy.Title, Width: dy.Size[0], Height: dy.Size[1], Theme: slides.Theme(dy.Theme)}

	files := make([]string, 0, len(f))
	for name := range f {
		if name != DeckFile {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	byID := map[string]*Slide{}
	from := map[string]string{}
	for _, name := range files {
		s, err := readSlide(strings.ReplaceAll(f[name], "\r\n", "\n"), asset)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if other, twice := from[s.ID]; twice {
			return nil, fmt.Errorf("%s: slide %s is in %s already", name, s.ID, path.Base(other))
		}
		byID[s.ID], from[s.ID] = s, name
	}
	for _, id := range dy.Slides {
		s, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%s: slide %q has no file, or is listed twice", DeckFile, id)
		}
		delete(byID, id)
		d.Slides = append(d.Slides, s)
	}
	for _, name := range files {
		for id := range byID {
			if from[id] == name {
				return nil, fmt.Errorf("%s: slide %q is not listed in %s", name, id, DeckFile)
			}
		}
	}
	if len(d.Slides) == 0 {
		return nil, fmt.Errorf("%s: a presentation needs a slide", DeckFile)
	}
	return d, nil
}

func readSlide(src string, asset func(string) (string, bool)) (*Slide, error) {
	src = strings.TrimPrefix(src, "\ufeff")
	head, ok := strings.CutPrefix(src, "---\n")
	if !ok {
		return nil, errors.New("does not start with ---")
	}
	head, body, ok := strings.Cut("\n"+head, "\n---\n")
	if !ok {
		if head, ok = strings.CutSuffix("\n"+strings.TrimPrefix(src, "---\n"), "\n---"); !ok {
			return nil, errors.New("the front matter does not end with ---")
		}
	}
	var sy slideYAML
	// The blank line stands for the first ---, so that line numbers are right.
	if err := readYAML(head, &sy); err != nil {
		return nil, err
	}
	s := &Slide{ID: sy.ID, Layout: sy.Layout, Background: sy.Background, Hidden: sy.Hidden}
	if s.ID == "" {
		return nil, errors.New("id is missing")
	}
	byID := map[string]*Element{}
	for _, ey := range sy.Elements {
		e := &Element{Element: slides.Element{Id: ey.ID, Type: slides.ElementType(ey.Type), Shape: ey.Shape,
			X: ey.X, Y: ey.Y, W: ey.W, H: ey.H, Rot: ey.Rot, Fill: ey.Fill, Stroke: ey.Stroke, StrokeWidth: ey.StrokeWidth,
			FontSize: ey.FontSize, Color: ey.Color, Font: ey.Font, Align: ey.Align, VAlign: ey.VAlign, Role: ey.Role, Alt: ey.Alt}}
		if ey.Asset != "" {
			if m := hashRe.FindStringSubmatch(ey.Asset); m != nil {
				e.Asset = m[1]
			}
			if asset != nil {
				if hash, ok := asset(ey.Asset); ok {
					e.Asset = hash
				}
			}
			if e.Asset == "" {
				return nil, fmt.Errorf("element %s: %s/%s does not exist", ey.ID, AssetDir, ey.Asset)
			}
		}
		if byID[e.Id] != nil {
			return nil, fmt.Errorf("element %s is there twice", e.Id)
		}
		byID[e.Id] = e
		s.Elements = append(s.Elements, e)
	}

	var target *Text // of the section being read
	title := false
	var section []string
	finish := func() {
		if target != nil {
			*target = parseText(section, title)
		}
		section = nil
	}
	for _, l := range strings.Split(body, "\n") {
		m := sectionRe.FindStringSubmatch(strings.TrimRight(l, " \t\r"))
		if m == nil {
			if target == nil && strings.TrimSpace(l) != "" {
				return nil, fmt.Errorf("%q belongs to no element: put <!-- id --> above it", l)
			}
			section = append(section, l)
			continue
		}
		finish()
		if m[2] == notesSection && m[1] == "" {
			target, title = &s.Notes, false
		} else {
			e := byID[m[2]]
			if e == nil || !hasText(e.Type) {
				return nil, fmt.Errorf("<!-- %s -->: there is no text box or shape %q", m[1]+m[2], m[2])
			}
			target, title = &e.Text, e.Role == "title"
		}
		if *target != nil {
			return nil, fmt.Errorf("<!-- %s --> is there twice", m[1]+m[2])
		}
	}
	finish()
	return s, nil
}
