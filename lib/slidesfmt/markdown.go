package slidesfmt

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/slides"
)

// The Markdown of a text box: one line per line of the text, with **bold**,
// *italic*, ~~struck~~ and <u>underlined</u>, "- " and "1. " lists and "> "
// for an indented line; four spaces go one level deeper. Every text has
// exactly one way to be written, and reading that gives the text back.

const (
	bold uint8 = 1 << iota
	italic
	strike
	underline
)

var formats = []struct {
	bit         uint8
	key         string
	open, close string
}{
	{underline, "underline", "<u>", "</u>"},
	{strike, "strikethrough", "~~", "~~"},
	{bold, "bold", "**", "**"},
	{italic, "italic", "*", "*"},
}

type char struct {
	r rune
	f uint8 // formats
}

// line is one line of a text. list is as in a pad: "", bullet1, number2,
// indent1.
type line struct {
	list  string
	chars []char
}

// Text is the text of a box as the format sees it. A text always has a line;
// nil means that the file does not say what the text is.
type Text []line

const maxLevel = 16

var listRe = regexp.MustCompile(`^(bullet|number|indent)([0-9]{1,3})$`)

// knownList is the nearest list the format can write.
func knownList(list string) string {
	m := listRe.FindStringSubmatch(list)
	if m == nil {
		n := strings.TrimLeft(list, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
		if m = listRe.FindStringSubmatch("bullet" + n); m == nil {
			return "bullet1"
		}
	}
	level, _ := strconv.Atoi(m[2])
	return m[1] + strconv.Itoa(min(max(level, 1), maxLevel))
}

// settle takes the formats off white space where a run begins or ends:
// "**bold** text", never "**bold **text". Nobody sees the difference, and
// Markdown knows no such thing.
func (l line) settle() {
	c := l.chars
	for i := 0; i < len(c); {
		if !unicode.IsSpace(c[i].r) {
			i++
			continue
		}
		end := i
		for end < len(c) && unicode.IsSpace(c[end].r) {
			end++
		}
		var f uint8
		if i > 0 && end < len(c) {
			f = c[i-1].f & c[end].f
		}
		for ; i < end; i++ {
			c[i].f = f
		}
	}
}

// --- writing ------------------------------------------------------------------

// markdown writes the text. The first line of a title is a heading.
func (t Text) markdown(title bool) []string {
	first, last := 0, len(t)-1
	blank := func(l line) bool { return l.list == "" && len(l.chars) == 0 }
	if len(t) == 0 || len(t) == 1 && blank(t[0]) {
		return nil
	}
	for first < last && blank(t[first]) {
		first++
	}
	for last > first && blank(t[last]) {
		last--
	}
	out := make([]string, 0, len(t))
	for i, l := range t {
		switch {
		case !blank(l):
			out = append(out, l.markdown(title && i == 0))
		case i < first || i > last || first == last && blank(t[first]):
			out = append(out, `\`) // else it would be lost around the section
		default:
			out = append(out, "")
		}
	}
	return out
}

func (l line) markdown(heading bool) string {
	var b strings.Builder
	if l.list != "" {
		m := listRe.FindStringSubmatch(l.list)
		level, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "indent":
			b.WriteString(strings.Repeat("> ", level))
		case "number":
			b.WriteString(strings.Repeat("    ", level-1) + "1. ")
		default:
			b.WriteString(strings.Repeat("    ", level-1) + "- ")
		}
		if len(l.chars) == 0 {
			return strings.TrimRight(b.String(), " ")
		}
	} else if heading {
		b.WriteString("# ")
	}

	var open []int // formats, the innermost last
	now := uint8(0)
	to := func(f uint8) {
		// Close down to the innermost format that ends, in their order.
		for i := len(open) - 1; i >= 0; i-- {
			if fm := formats[open[i]]; f&fm.bit == 0 {
				b.WriteString(fm.close)
				open = slices.Delete(open, i, i+1)
			}
		}
		for i, fm := range formats {
			if f&fm.bit != 0 && now&fm.bit == 0 {
				b.WriteString(fm.open)
				open = append(open, i)
			}
		}
		now = f
	}
	number := 0 // digits at the start, which "." or ")" would make a list
	for number < len(l.chars) && l.chars[number].r >= '0' && l.chars[number].r <= '9' {
		number++
	}
	at := func(i int) rune {
		if i < len(l.chars) {
			return l.chars[i].r
		}
		return -1
	}
	for i, c := range l.chars {
		to(c.f)
		edge := i == 0 || i == len(l.chars)-1
		switch r := c.r; {
		case r < ' ' && r != '\t', r == 0x7f, edge && (r == ' ' || r == '\t'):
			b.WriteString("&#" + strconv.Itoa(int(r)) + ";")
			continue
		case r == '\\', r == '*', r == '~',
			r == '&' && at(i+1) == '#',
			r == '<' && l.tagAt(i),
			i == 0 && (r == '#' || r == '>' || r == '-' || r == '+'),
			i == number && i > 0 && (r == '.' || r == ')'):
			b.WriteByte('\\')
		}
		b.WriteRune(c.r)
	}
	to(0)
	return b.String()
}

func (l line) tagAt(i int) bool {
	rest := make([]rune, 0, 4)
	for _, c := range l.chars[i:min(i+4, len(l.chars))] {
		rest = append(rest, c.r)
	}
	s := string(rest)
	return strings.HasPrefix(s, "<u>") || s == "</u>" || s == "<!--"
}

// --- reading ------------------------------------------------------------------

var (
	itemRe   = regexp.MustCompile(`^([ \t]*)(?:[-+*]|([0-9]{1,9})[.)])(?:[ \t]+(.*))?$`)
	entityRe = regexp.MustCompile(`^&#([0-9]{1,7});`)
)

// parseText reads what markdown wrote, and what people write by hand.
func parseText(lines []string, title bool) Text {
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t\r")
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return Text{{}}
	}
	// This format indents by four spaces a level; by hand, two are common.
	unit := 4
	for _, s := range lines {
		if m := itemRe.FindStringSubmatch(s); m != nil && width(m[1])%4 != 0 {
			unit = 2
		}
	}
	out := make(Text, 0, len(lines))
	for i, s := range lines {
		var l line
		switch m := itemRe.FindStringSubmatch(s); {
		case s == `\`:
		case title && i == 0 && strings.HasPrefix(s, "# "):
			l.chars = parseInline(strings.TrimLeft(s[2:], " \t"))
		case m != nil:
			kind := "bullet"
			if m[2] != "" {
				kind = "number"
			}
			l.list = kind + strconv.Itoa(min(width(m[1])/unit+1, maxLevel))
			l.chars = parseInline(m[3])
		case strings.HasPrefix(s, ">"):
			level := 0
			for strings.HasPrefix(s, ">") {
				s = strings.TrimLeft(s[1:], " \t")
				level++
			}
			l.list = "indent" + strconv.Itoa(min(level, maxLevel))
			l.chars = parseInline(s)
		default:
			l.chars = parseInline(s)
		}
		l.settle()
		out = append(out, l)
	}
	return out
}

func width(indent string) int { return len(strings.ReplaceAll(indent, "\t", "    ")) }

// parseInline reads the formats of one line. A mark that is not closed on
// the line, or stands between spaces, is just a character.
func parseInline(s string) []char {
	type piece struct {
		text string // of a mark: how it is written
		mark uint8
		on   bool
	}
	var pieces []piece
	opened := map[uint8]int{} // the piece that opened a format
	text := func(t string) { pieces = append(pieces, piece{text: t}) }
	mark := func(bit uint8, written string, canOpen, canClose bool) {
		at, isOpen := opened[bit]
		switch {
		case isOpen && canClose && at != len(pieces)-1:
			pieces = append(pieces, piece{text: written, mark: bit})
			delete(opened, bit)
		case !isOpen && canOpen:
			opened[bit] = len(pieces)
			pieces = append(pieces, piece{text: written, mark: bit, on: true})
		default:
			text(written)
		}
	}
	rs := []rune(s)
	space := func(i int) bool { return i < 0 || i >= len(rs) || unicode.IsSpace(rs[i]) }
	for i := 0; i < len(rs); {
		switch r := rs[i]; r {
		case '\\':
			if i+1 < len(rs) && rs[i+1] < 0x80 && (unicode.IsPunct(rs[i+1]) || unicode.IsSymbol(rs[i+1])) {
				text(string(rs[i+1]))
				i += 2
				continue
			}
		case '&':
			if m := entityRe.FindStringSubmatch(string(rs[i:min(i+11, len(rs))])); m != nil {
				if n, _ := strconv.Atoi(m[1]); n != '\n' && n <= unicode.MaxRune && (n < 0xd800 || n > 0xdfff) {
					text(string(rune(n)))
					i += len(m[0])
					continue
				}
			}
		case '<':
			if rest := string(rs[i:min(i+4, len(rs))]); strings.HasPrefix(rest, "<u>") {
				mark(underline, "<u>", true, false)
				i += 3
				continue
			} else if rest == "</u>" {
				mark(underline, "</u>", false, true)
				i += 4
				continue
			}
		case '*', '~':
			end := i
			for end < len(rs) && rs[end] == r {
				end++
			}
			run, canOpen, canClose := end-i, !space(end), !space(i-1)
			switch {
			case r == '~' && run == 2:
				mark(strike, "~~", canOpen, canClose)
			case r == '*' && run <= 3:
				if run >= 2 {
					mark(bold, "**", canOpen, canClose)
				}
				if run != 2 {
					mark(italic, "*", canOpen, canClose)
				}
			default:
				text(string(rs[i:end]))
			}
			i = end
			continue
		}
		text(string(rs[i]))
		i++
	}
	for _, at := range opened {
		pieces[at].mark = 0
	}
	var out []char
	f := uint8(0)
	for _, p := range pieces {
		switch {
		case p.mark != 0 && p.on:
			f |= p.mark
		case p.mark != 0:
			f &^= p.mark
		default:
			for _, r := range p.text {
				out = append(out, char{r, f})
			}
		}
	}
	return out
}

// --- attributed texts -----------------------------------------------------------

// cell is one character of an attributed text, as the format sees it: a
// character, a newline, or the marker that makes a line a list item (list).
type cell struct {
	r    rune
	list string
	f    uint8
	// before counts the characters in front that the format does not show
	// (line markers of other kinds). They share the cell's fate.
	before int
	// stray: one of them would make the line a list item if it came first.
	stray bool
}

// cellsOf takes an attributed text apart; the final newline is the last cell.
func cellsOf(t apool.AText, pool *apool.APool) ([]cell, error) {
	ops, err := changeset.DeserializeOps(t.Attribs)
	if err != nil {
		return nil, err
	}
	rs := []rune(t.Text)
	var cells []cell
	hidden, stray := 0, false
	for _, op := range *ops {
		attrs := changeset.FromString(op.Attribs, pool)
		var f uint8
		for _, fm := range formats {
			if v := attrs.Get(fm.key); v != nil && *v == "true" {
				f |= fm.bit
			}
		}
		marker := attrs.Get("lmkr")
		n := min(op.Chars, len(rs))
		for _, r := range rs[:n] {
			if marker != nil && *marker != "" && r == '*' {
				starts := len(cells) == 0 || cells[len(cells)-1].r == '\n'
				if list := attrs.Get("list"); starts && list != nil && *list != "" {
					cells = append(cells, cell{list: knownList(*list), before: hidden, stray: stray})
					hidden, stray = 0, false
				} else {
					hidden++
					stray = stray || !starts
				}
				continue
			}
			c := cell{r: r, f: f, before: hidden, stray: stray}
			if r == '\n' {
				c.f = 0
			}
			cells = append(cells, c)
			hidden, stray = 0, false
		}
		rs = rs[n:]
	}
	return cells, nil
}

// cells is the text as cellsOf would give it.
func (t Text) cells() []cell {
	var out []cell
	for _, l := range t {
		if l.list != "" {
			out = append(out, cell{list: l.list})
		}
		for _, c := range l.chars {
			out = append(out, cell{r: c.r, f: c.f})
		}
		out = append(out, cell{r: '\n'})
	}
	return out
}

// textOf is an attributed text as the format sees it, and its cells with
// the same formats.
func textOf(t apool.AText, pool *apool.APool) (Text, []cell, error) {
	cells, err := cellsOf(t, pool)
	if err != nil {
		return nil, nil, err
	}
	var out Text
	var l line
	from := 0 // the first character of the line in cells
	for i, c := range cells {
		switch {
		case c.r == '\n' && c.list == "":
			l.settle()
			for k, ch := range l.chars {
				cells[from+k].f = ch.f
			}
			out = append(out, l)
			l, from = line{}, i+1
		case c.list != "":
			l.list, from = c.list, i+1 // always the first of its line
		default:
			l.chars = append(l.chars, char{c.r, c.f})
		}
	}
	return out, cells, nil
}

// wirePool numbers the attributes of an op's texts.
type wirePool struct{ apool.APool }

func newWirePool() *wirePool { return &wirePool{apool.NewAPool()} }

func (p *wirePool) entries() slides.PoolEntries {
	if len(p.NumToAttrib) == 0 {
		return nil
	}
	out := slides.PoolEntries{}
	for n, a := range p.NumToAttrib {
		out[n] = []string{a.Key, a.Value}
	}
	return out
}

// attribs are the attributes of an inserted cell.
func (c cell) attribs(author string, pool *wirePool) string {
	m := changeset.NewAttributeMap(&pool.APool)
	if author != "" {
		m.Set("author", author)
	}
	if c.list != "" {
		m.Set("insertorder", "first").Set("lmkr", "1").Set("list", c.list)
	}
	for _, fm := range formats {
		if c.f&fm.bit != 0 {
			m.Set(fm.key, "true")
		}
	}
	return m.String()
}

func (c cell) text() string {
	if c.list != "" {
		return "*"
	}
	return string(c.r)
}

// attributed makes the text of a new box.
func (t Text) attributed(author string, pool *wirePool) (apool.AText, error) {
	empty := slides.EmptyText()
	cs := changesetBetween(empty, []cell{{r: '\n'}}, t.cells(), author, pool)
	if cs == "" {
		return empty, nil
	}
	out, err := changeset.ApplyToAText(cs, empty, pool.APool)
	if err != nil {
		return empty, err
	}
	return *out, nil
}
