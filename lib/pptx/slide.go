package pptx

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/utils"
)

const defaultFontSize = 36.0

var hexColor = regexp.MustCompile(`^#([0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

func (w *writer) emu(px float64) int64 { return int64(math.Round(px * w.scale)) }

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// esc escapes text for XML; characters XML cannot hold become U+FFFD.
func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// parseColor splits a CSS colour of the model (#rgb, #rgba, #rrggbb,
// #rrggbbaa, transparent) into RRGGBB and opacity (0 to 1).
func parseColor(c string) (hex string, alpha float64) {
	if !hexColor.MatchString(c) { // transparent, or nothing the model knows
		return "000000", 0
	}
	h := c[1:]
	if len(h) <= 4 {
		var b strings.Builder
		for _, r := range h {
			b.WriteRune(r)
			b.WriteRune(r)
		}
		h = b.String()
	}
	alpha = 1
	if len(h) == 8 {
		if v, err := strconv.ParseUint(h[6:], 16, 8); err == nil {
			alpha = float64(v) / 255
		}
	}
	return strings.ToUpper(h[:6]), alpha
}

// opaque is the colour if it can be seen, else "".
func opaque(c string) string {
	if _, alpha := parseColor(c); alpha == 0 {
		return ""
	}
	return c
}

func solidFill(color string) string {
	hex, alpha := parseColor(color)
	if alpha == 0 {
		return `<a:noFill/>`
	}
	if alpha < 1 {
		return fmt.Sprintf(`<a:solidFill><a:srgbClr val="%s"><a:alpha val="%d"/></a:srgbClr></a:solidFill>`, hex, int(math.Round(alpha*100000)))
	}
	return `<a:solidFill><a:srgbClr val="` + hex + `"/></a:solidFill>`
}

func background(color string) string {
	// A slide cannot be see-through; the editor shows it on white.
	return `<p:bg><p:bgPr>` + solidFill(or(opaque(color), "#ffffff")) + `<a:effectLst/></p:bgPr></p:bg>`
}

// font is the first family of a CSS font list, by default the theme's.
func (w *writer) font(f string) string {
	first, _, _ := strings.Cut(or(f, w.deck.Theme.Font), ",")
	return or(strings.Trim(first, ` '`), defaultFont)
}

// frame is the position and size of a box; rot in degrees, clockwise about
// its centre, as in the editor.
func (w *writer) frame(x, y, width, height, rot float64) string {
	attr := ""
	if r := math.Mod(math.Mod(rot, 360)+360, 360); r != 0 {
		attr = fmt.Sprintf(` rot="%d"`, int64(math.Round(r*60000))%21600000)
	}
	return fmt.Sprintf(`<a:xfrm%s><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`,
		attr, w.emu(x), w.emu(y), w.emu(width), w.emu(height))
}

func emptyText(t *apool.AText) bool { return t == nil || strings.Trim(t.Text, "\n") == "" }

func (w *writer) slide(s *slides.Slide) (string, error) {
	var b strings.Builder
	b.WriteString(header + `<p:sld` + rootNS)
	if s.Hidden {
		b.WriteString(` show="0"`)
	}
	b.WriteString(`><p:cSld>`)
	if s.Background != "" {
		b.WriteString(background(s.Background))
	}
	b.WriteString(`<p:spTree>` + groupSp)
	titled := false
	for i, e := range s.Elements {
		// An empty layout box shows nothing in the editor's slides either.
		if e.Type == slides.TypeText && e.Role != "" && emptyText(e.Text) {
			continue
		}
		title := !titled && e.Type == slides.TypeText && e.Role == "title"
		titled = titled || title
		if err := w.element(&b, e, i+2, title); err != nil {
			return "", err
		}
	}
	b.WriteString(`</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sld>`)
	return b.String(), nil
}

func (w *writer) element(b *strings.Builder, e *slides.Element, id int, title bool) error {
	name := fmt.Sprintf(`<p:cNvPr id="%d" name="%s"`, id, esc(e.Id))
	if e.Alt != "" {
		name += ` descr="` + esc(e.Alt) + `"`
	}
	name += `/>`

	if e.Type == slides.TypeLine {
		// The line runs through the middle of its box.
		width := e.StrokeWidth
		if width == 0 {
			width = 4
		}
		head := ""
		if e.Shape == "arrow" {
			head = `<a:tailEnd type="triangle"/>`
		}
		b.WriteString(`<p:cxnSp><p:nvCxnSpPr>` + name + `<p:cNvCxnSpPr/><p:nvPr/></p:nvCxnSpPr><p:spPr>` +
			w.frame(e.X, e.Y+e.H/2, e.W, 0, e.Rot) + `<a:prstGeom prst="line"><a:avLst/></a:prstGeom>` +
			w.line(or(e.Stroke, or(w.deck.Theme.TextColor, "#333333")), width, head) + `</p:spPr></p:cxnSp>`)
		return nil
	}

	if e.Type == slides.TypeImage {
		media, err := w.image(e.Asset)
		if err != nil {
			return err
		}
		if media != "" {
			rid := w.imageRel("../media/" + media)
			b.WriteString(`<p:pic><p:nvPicPr>` + name + `<p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr><p:nvPr/></p:nvPicPr>` +
				`<p:blipFill><a:blip r:embed="` + rid + `"/><a:stretch><a:fillRect/></a:stretch></p:blipFill><p:spPr>` +
				w.frame(e.X, e.Y, e.W, e.H, e.Rot) + `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:pic>`)
			return nil
		}
	}

	x, y, height := e.X, e.Y, e.H
	geometry := `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`
	fill, line := `<a:noFill/>`, ""
	color := or(e.Color, or(w.deck.Theme.TextColor, "#1a2230"))
	align := or(e.Align, "left")
	text := e.Text
	box := ` txBox="1"`
	switch e.Type {
	case slides.TypeShape:
		geometry = shapeGeometry(e)
		if e.Shape == "callout" {
			// PowerPoint's bubble is the box without its tip.
			height = e.H * 0.78
			t := e.Rot * math.Pi / 180
			up := (e.H - height) / 2
			x += up * math.Sin(t)
			y += (e.H-height)/2 - up*math.Cos(t)
		}
		fill = solidFill(or(e.Fill, or(w.deck.Theme.Accent, "#4a6cf7")))
		if e.Stroke != "" && e.StrokeWidth > 0 {
			line = w.line(e.Stroke, e.StrokeWidth, "")
		} else {
			line = `<a:ln><a:noFill/></a:ln>`
		}
		color = or(e.Color, or(w.deck.Theme.TextColor, "#ffffff"))
		align = or(e.Align, "center")
		box = ""
	case slides.TypeImage:
		// Its image is gone: the grey box the editor shows.
		fill = solidFill("#e5e8ec")
		box = ""
	}
	placeholder := `<p:nvPr/>`
	if title {
		placeholder, box = `<p:nvPr><p:ph type="title"/></p:nvPr>`, ""
	}
	b.WriteString(`<p:sp><p:nvSpPr>` + name + `<p:cNvSpPr` + box + `/>` + placeholder + `</p:nvSpPr><p:spPr>` +
		w.frame(x, y, e.W, height, e.Rot) + geometry + fill + line + `</p:spPr>`)
	if text != nil {
		size := e.FontSize
		if size == 0 {
			size = defaultFontSize
		}
		anchor := map[string]string{"top": "t", "bottom": "b"}[e.VAlign]
		side, over := w.emu(size*0.3), w.emu(size*0.2)
		fmt.Fprintf(b, `<p:txBody><a:bodyPr wrap="square" lIns="%d" tIns="%d" rIns="%d" bIns="%d" anchor="%s"><a:noAutofit/></a:bodyPr><a:lstStyle/>`,
			side, over, side, over, or(anchor, "ctr"))
		b.WriteString(w.paragraphs(text, align, runStyle(color, w.font(e.Font)), size) + `</p:txBody>`)
	}
	b.WriteString(`</p:sp>`)
	return nil
}

// imageRel is the slide's relationship to an image, one for all its uses.
func (w *writer) imageRel(target string) string {
	for _, r := range w.rels {
		if r.target == target {
			return r.id
		}
	}
	id := fmt.Sprintf("rId%d", 10+len(w.rels))
	w.rels = append(w.rels, rel{id, "image", target})
	return id
}

func (w *writer) line(color string, width float64, end string) string {
	return fmt.Sprintf(`<a:ln w="%d">%s%s</a:ln>`, min(w.emu(width), 20116800), solidFill(color), end)
}

// shapeGeometry is the preset for a shape, adjusted to the outline the
// editor draws (shapePath in render.ts).
func shapeGeometry(e *slides.Element) string {
	prst, adjust := e.Shape, ""
	guide := func(name string, v float64) {
		adjust += fmt.Sprintf(`<a:gd name="%s" fmla="val %d"/>`, name, int64(math.Round(v)))
	}
	switch e.Shape {
	case "roundRect":
		guide("adj", 16000)
	case "rightArrow", "leftArrow":
		guide("adj1", 50000)
		if short := math.Min(e.W, e.H); short > 0 {
			guide("adj2", math.Min(e.W*0.4, e.H)/short*100000)
		}
	case "star5":
		guide("adj", 19000)
		guide("hf", 105146)
		guide("vf", 110557)
	case "callout":
		prst = "wedgeRectCallout"
		guide("adj1", -28000) // the tip, from the bubble's centre
		guide("adj2", (1-0.39)/0.78*100000)
	}
	return `<a:prstGeom prst="` + prst + `"><a:avLst>` + adjust + `</a:avLst></a:prstGeom>`
}

func runStyle(color, font string) string {
	return solidFill(color) + `<a:latin typeface="` + esc(font) + `"/><a:cs typeface="` + esc(font) + `"/>`
}

type paragraph struct {
	runs strings.Builder
	list string // as in a pad: bullet1, number2, indent1
}

// paragraphs writes the lines of an attributed text. style is what every run
// has in common; size is the font size in slide px (0: the default).
func (w *writer) paragraphs(t *apool.AText, align, style string, size float64) string {
	sz := ""
	if size > 0 {
		// Font sizes count in hundredths of a point, 12700 EMU each point.
		sz = fmt.Sprintf(` sz="%d"`, max(100, min(400000, int64(math.Round(size*w.scale/127)))))
	}
	lines := []*paragraph{{}}
	rest := t.Text
	ops, err := changeset.DeserializeOps(t.Attribs)
	if err == nil {
		for _, op := range *ops {
			cut := utils.RuneByteOffset(rest, op.Chars)
			run := rest[:cut]
			rest = rest[cut:]
			attrs := changeset.FromString(op.Attribs, &w.deck.Pool)
			on := func(key string) bool { v := attrs.Get(key); return v != nil && *v == "true" }
			if marker := attrs.Get("lmkr"); marker != nil && *marker != "" {
				// A list line starts with a marker character of its own.
				if list := attrs.Get("list"); list != nil {
					lines[len(lines)-1].list = *list
				}
				run = strings.TrimPrefix(run, "*")
			}
			format := ""
			if on("bold") {
				format += ` b="1"`
			}
			if on("italic") {
				format += ` i="1"`
			}
			if on("underline") {
				format += ` u="sng"`
			}
			if on("strikethrough") {
				format += ` strike="sngStrike"`
			}
			for i, piece := range strings.Split(run, "\n") {
				if i > 0 {
					lines = append(lines, &paragraph{})
				}
				if piece != "" {
					lines[len(lines)-1].runs.WriteString(`<a:r><a:rPr lang="en-US"` + sz + format + ` dirty="0">` + style + `</a:rPr><a:t>` + esc(piece) + `</a:t></a:r>`)
				}
			}
		}
	}
	// The newline every text ends with opens no further line.
	if len(lines) > 1 {
		lines = lines[:len(lines)-1]
	}
	algn := map[string]string{"left": "l", "center": "ctr", "right": "r", "justify": "just"}[align]
	if algn != "" {
		algn = ` algn="` + algn + `"`
	}
	var b strings.Builder
	for _, p := range lines {
		indent, bullet := w.list(p.list, size)
		b.WriteString(`<a:p><a:pPr` + indent + algn + `>` + bullet + `</a:pPr>` + p.runs.String())
		if p.runs.Len() == 0 {
			b.WriteString(`<a:endParaRPr lang="en-US"` + sz + ` dirty="0">` + style + `</a:endParaRPr>`)
		}
		b.WriteString(`</a:p>`)
	}
	return b.String()
}

// list is the indent and bullet of a list line.
func (w *writer) list(list string, size float64) (attrs, bullet string) {
	kind := strings.TrimRight(list, "0123456789")
	level, err := strconv.Atoi(strings.TrimPrefix(list, kind))
	if kind == "" || err != nil || level < 1 {
		return ` marL="0" indent="0"`, `<a:buNone/>`
	}
	level = min(level, 9)
	if size == 0 {
		size = 16
	}
	step := w.emu(size * 1.2)
	attrs = fmt.Sprintf(` marL="%d" indent="%d" lvl="%d"`, min(step*int64(level), 51206400), -min(step, 51206400), level-1)
	switch kind {
	case "bullet":
		return attrs, `<a:buFont typeface="Arial"/><a:buChar char="•"/>`
	case "number":
		return attrs, `<a:buFont typeface="+mj-lt"/><a:buAutoNum type="arabicPeriod"/>`
	}
	return attrs, `<a:buNone/>`
}
