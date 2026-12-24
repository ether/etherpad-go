package slidesfmt

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
)

// changesetBetween changes the text t, whose cells are old, into next: what
// stays keeps its author and everything the format does not show. It is ""
// when nothing changes.
func changesetBetween(t apool.AText, old, next []cell, author string, pool *wirePool) string {
	raw := []rune(t.Text)
	b := changeset.NewBuilder(len(raw))
	changed := false
	pos := 0      // in raw
	start := true // the new text is at the start of a line
	keep := func(o, n cell) {
		if o.stray && start {
			changed = true
			b.Remove(o.before, 0)
			pos += o.before
		} else if o.before > 0 {
			b.KeepText(string(raw[pos:pos+o.before]), nil, &pool.APool)
			pos += o.before
		}
		var set []string
		for _, fm := range formats {
			if (o.f^n.f)&fm.bit != 0 {
				v := ""
				if n.f&fm.bit != 0 {
					v = "true"
				}
				set = append(set, fm.key, v)
			}
		}
		attribs := ""
		if len(set) > 0 && o.list == "" {
			changed = true
			m := changeset.NewAttributeMap(&pool.APool)
			for i := 0; i < len(set); i += 2 {
				m.Set(set[i], set[i+1])
			}
			attribs = m.String()
		}
		args := changeset.AttribsString(attribs)
		b.KeepText(string(raw[pos]), &args, &pool.APool)
		pos++
		start = o.r == '\n'
	}
	remove := func(cells []cell) {
		n := len(cells)
		for _, c := range cells {
			n += c.before
		}
		if n == 0 {
			return
		}
		changed = true
		gone := string(raw[pos : pos+n])
		pos += n
		if i := strings.LastIndexByte(gone, '\n'); i >= 0 {
			b.Remove(utf8.RuneCountInString(gone[:i+1]), strings.Count(gone, "\n"))
			gone = gone[i+1:]
		}
		if gone != "" {
			b.Remove(utf8.RuneCountInString(gone), 0)
		}
	}
	insert := func(cells []cell) {
		for i := 0; i < len(cells); {
			changed = true
			attribs := cells[i].attribs(author, pool)
			var s strings.Builder
			for ; i < len(cells) && cells[i].attribs(author, pool) == attribs; i++ {
				s.WriteString(cells[i].text())
			}
			b.Insert(s.String(), changeset.AttribsString(attribs), &pool.APool)
			start = cells[i-1].r == '\n'
		}
	}

	// The final newline is in both texts and stays.
	o, n := old[:len(old)-1], next[:len(next)-1]
	i, j := 0, 0
	for _, m := range matches(o, n) {
		remove(o[i:m.a])
		insert(n[j:m.b])
		for k := range m.n {
			keep(o[m.a+k], n[m.b+k])
		}
		i, j = m.a+m.n, m.b+m.n
	}
	remove(o[i:])
	insert(n[j:])
	if !changed {
		return ""
	}
	keep(old[len(old)-1], cell{r: '\n'})
	return b.ToString()
}

// match is a stretch of n cells that two texts have in common.
type match struct{ a, b, n int }

func same(a, b cell) bool { return a.r == b.r && a.list == b.list }

// matches finds what two texts have in common, in whole words.
func matches(a, b []cell) []match {
	start := 0
	for start < len(a) && start < len(b) && same(a[start], b[start]) {
		start++
	}
	end := 0
	for end < len(a)-start && end < len(b)-start && same(a[len(a)-1-end], b[len(b)-1-end]) {
		end++
	}
	var out []match
	add := func(m match) {
		if m.n == 0 {
			return
		}
		if k := len(out) - 1; k >= 0 && out[k].a+out[k].n == m.a && out[k].b+out[k].n == m.b {
			out[k].n += m.n
			return
		}
		out = append(out, m)
	}
	add(match{0, 0, start})
	midA, midB := a[start:len(a)-end], b[start:len(b)-end]
	for _, tokens := range []func([]cell) []token{words, lines} {
		ta, tb := tokens(midA), tokens(midB)
		pairs, ok := common(ta, tb)
		if !ok {
			continue // too different; try coarser
		}
		for _, p := range pairs {
			add(match{start + ta[p[0]].at, start + tb[p[1]].at, ta[p[0]].n})
		}
		break
	}
	add(match{len(a) - end, len(b) - end, end})
	return out
}

type token struct {
	text  string
	at, n int
}

func tokens(cells []cell, joins func(a, b cell) bool) []token {
	var out []token
	for i := 0; i < len(cells); {
		k := i + 1
		for k < len(cells) && joins(cells[k-1], cells[k]) {
			k++
		}
		var s strings.Builder
		for _, c := range cells[i:k] {
			s.WriteString(c.list)
			s.WriteRune(c.r)
		}
		out = append(out, token{s.String(), i, k - i})
		i = k
	}
	return out
}

func words(cells []cell) []token {
	part := func(c cell) bool {
		return c.list == "" && (unicode.IsLetter(c.r) || unicode.IsDigit(c.r) || unicode.IsMark(c.r))
	}
	return tokens(cells, func(a, b cell) bool { return part(a) && part(b) })
}

func lines(cells []cell) []token {
	return tokens(cells, func(a, _ cell) bool { return a.r != '\n' })
}

// maxEdits bounds the search for common words: its memory grows with the
// square.
const maxEdits = 1500

// common is Myers' diff: the index pairs of equal tokens, in order. It gives
// up on texts more than maxEdits tokens apart.
func common(a, b []token) (pairs [][2]int, ok bool) {
	limit := min(len(a)+len(b), maxEdits)
	v := map[int]int{1: 0}
	var trace []map[int]int
	for d := 0; d <= limit; d++ {
		step := make(map[int]int, d+1)
		trace = append(trace, step)
		for k := -d; k <= d; k += 2 {
			x := 0
			if k == -d || k != d && v[k-1] < v[k+1] {
				x = v[k+1]
			} else {
				x = v[k-1] + 1
			}
			for x < len(a) && x-k < len(b) && a[x].text == b[x-k].text {
				x++
			}
			v[k], step[k] = x, x
			if x < len(a) || x-k < len(b) {
				continue
			}
			// Walk back from the end.
			for y := x - k; d >= 0; d-- {
				prevX, prevY := 0, 0
				if d > 0 {
					last := trace[d-1]
					if k == -d || k != d && last[k-1] < last[k+1] {
						k++
						prevX = last[k]
					} else {
						k--
						prevX = last[k]
					}
					prevY = prevX - k
				}
				for x > prevX && y > prevY && a[x-1].text == b[y-1].text {
					x, y = x-1, y-1
					pairs = append(pairs, [2]int{x, y})
				}
				x, y = prevX, prevY
			}
			for i, j := 0, len(pairs)-1; i < j; i, j = i+1, j-1 {
				pairs[i], pairs[j] = pairs[j], pairs[i]
			}
			return pairs, true
		}
	}
	return nil, false
}
