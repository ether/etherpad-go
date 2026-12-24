package slidesfmt

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func md(t Text) string { return strings.Join(t.markdown(false), "\n") }

func parse(s string) Text { return parseText(strings.Split(s, "\n"), false) }

func TestMarkdownByHand(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                        "plain",
		"**b** *i* ~~s~~ ***bi***":     "**b** *i* ~~s~~ ***bi***",
		"*i* ***bi***":                 "*i **bi***", // the same
		"<u>u **ub**</u>":              "<u>u **ub**</u>",
		"5 * 3 * 2":                    `5 \* 3 \* 2`,
		"2*3":                          `2\*3`,
		"**open":                       `\*\*open`,
		"a**b*c":                       `a\*\*b\*c`,
		"snake_case `code` [a](b)":     "snake_case `code` [a](b)",
		`C:\dir \* \\`:                 `C:\\dir \* \\`,
		"* a\n  * b\n    * c":          "- a\n    - b\n        - c",
		"- a\n    - b\n1) x\n    2. y": "- a\n    - b\n1. x\n    1. y",
		"> q\n>> r":                    "> q\n> > r",
		"-":                            "-",
		"-x\n1.5\n#tag":                "\\-x\n1\\.5\n\\#tag",
		"\n\na\n\nb  \n\n":             "a\n\nb",
		"\\\na\n\\":                    "\\\na\n\\",
		"**a **b":                      `\*\*a \*\*b`,
		"****":                         `\*\*\*\*`,
	} {
		assert.Equal(t, want, md(parse(in)), in)
		assert.Equal(t, want, md(parse(want)), "stays as written: "+want)
	}
}

func TestTitleIsAHeading(t *testing.T) {
	x := parseText([]string{"# Q3 **Report**", "# 2"}, true)
	assert.Equal(t, []string{"# Q3 **Report**", `\# 2`}, x.markdown(true))
	assert.Equal(t, "Q3 Report", plain(x[:1]))
	assert.Equal(t, x, parseText([]string{"Q3 **Report**", `\# 2`}, true), "the mark may be left out")
}

func plain(t Text) string {
	var out []string
	for _, l := range t {
		s := ""
		for _, c := range l.chars {
			s += string(c.r)
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

// alphabet has everything that means something somewhere.
var alphabet = []string{"a", "b", "word", " ", " ", "  ", "\t", "\n", "\n", "*", "**", "~", "~~", "_", "<", "<u>", "</u>", "<!--", "<!-- notes -->",
	"-", "- ", "+", "1", "1.", "2) ", ".", ">", "#", "# ", `\`, "&", "&#", "&#32;", ";", "`", "[", "😀", "é", "\u0301", "\u00a0", "\r", "\x01", "---", "|"}

// randomText is an attributed text such as the editor makes, and odder ones.
func randomText(r *rand.Rand, pool *apool.APool) apool.AText {
	t := changeset.MakeAText("\n", nil)
	for range r.IntN(12) {
		attrs := changeset.NewAttributeMap(pool)
		if r.IntN(2) == 0 {
			attrs.Set("author", "a."+string(rune('a'+r.IntN(3))))
		}
		s := ""
		if r.IntN(5) == 0 {
			s = "*"
			attrs.Set("lmkr", "1")
			switch r.IntN(6) {
			case 0:
				attrs.Set("align", "center") // no list: the format does not show it
			default:
				attrs.Set("list", []string{"bullet1", "bullet2", "bullet7", "number1", "number3", "indent1", "indent2", "task1"}[r.IntN(8)])
			}
		} else {
			for range 1 + r.IntN(4) {
				s += alphabet[r.IntN(len(alphabet))]
			}
			for _, fm := range formats {
				if r.IntN(4) == 0 {
					attrs.Set(fm.key, "true")
				}
			}
		}
		n := len([]rune(t.Text))
		at := r.IntN(n)
		if s == "*" {
			for at > 0 && []rune(t.Text)[at-1] != '\n' {
				at--
			}
		}
		a := attrs.String()
		cs, err := changeset.MakeSplice(t.Text, at, 0, s, &a, pool)
		if err != nil {
			panic(err)
		}
		next, err := changeset.ApplyToAText(cs, t, *pool)
		if err != nil {
			panic(err)
		}
		t = *next
	}
	return t
}

func TestEveryTextSurvivesMarkdown(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 20000 {
		pool := apool.NewAPool()
		at := randomText(r, &pool)
		text, _, err := textOf(at, &pool)
		require.NoError(t, err)
		for _, title := range []bool{false, true} {
			out := text.markdown(title)
			for _, l := range out {
				require.Equal(t, strings.TrimRight(l, " \t"), l, "no line ends in white space")
				require.False(t, sectionRe.MatchString(l), l)
			}
			back := parseText(append([]string{""}, append(out, "", "")...), title)
			require.Equal(t, normal(text), normal(back), "%d: %q\n%s", i, at.Text, strings.Join(out, "\n"))
		}
	}
}

func normal(t Text) Text {
	out := make(Text, len(t))
	for i, l := range t {
		out[i] = line{l.list, append([]char{}, l.chars...)}
	}
	return out
}

// Changing any text into any other gives that text, and what both have in
// common stays with its author.
func TestChangesetBetweenTexts(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 10000 {
		pool := apool.NewAPool()
		a, b := randomText(r, &pool), randomText(r, &pool)
		if i%2 == 0 { // or a small edit
			at := "*" + "0"
			pool.PutAttrib(apool.Attribute{Key: "author", Value: "a.z"}, nil)
			n := len([]rune(a.Text))
			from := r.IntN(n)
			cs, err := changeset.MakeSplice(a.Text, from, r.IntN(min(4, n-from)), "new", &at, &pool)
			require.NoError(t, err)
			next, err := changeset.ApplyToAText(cs, a, pool)
			require.NoError(t, err)
			b = *next
		}
		want, _, err := textOf(b, &pool)
		require.NoError(t, err)
		_, old, err := textOf(a, &pool)
		require.NoError(t, err)

		wire := newWirePool()
		cs := changesetBetween(a, old, want.cells(), "a.me", wire)
		// As the server takes it: through the deck's pool.
		d := slides.NewDeck()
		d.Pool = pool
		*d.Slides[0].Elements[0].Text = a
		doc := slides.NewDocument(d)
		if cs != "" {
			_, err = doc.Submit(slides.Op{Type: slides.OpText, Slide: "s1", Element: "title", Changeset: cs, Pool: wire.entries()})
			require.NoError(t, err, "%q -> %q: %s", a.Text, b.Text, cs)
			require.False(t, doc.Log()[0].Noop)
		}
		got, _, err := textOf(*d.Slides[0].Elements[0].Text, &d.Pool)
		require.NoError(t, err)
		require.Equal(t, normal(want), normal(got), "%q -> %q: %s", a.Text, b.Text, cs)

		// A new box gets the text too.
		wire = newWirePool()
		fresh, err := want.attributed("a.me", wire)
		require.NoError(t, err)
		got, _, err = textOf(fresh, &wire.APool)
		require.NoError(t, err)
		require.Equal(t, normal(want), normal(got))
	}
}

func TestSmallEditIsASmallChangeset(t *testing.T) {
	pool := apool.NewAPool()
	author := "*0"
	pool.PutAttrib(apool.Attribute{Key: "author", Value: "a.old"}, nil)
	cs, err := changeset.MakeSplice("\n", 0, 0, "The quick brown fox\njumps over\nthe lazy dog", &author, &pool)
	require.NoError(t, err)
	at, err := changeset.ApplyToAText(cs, slides.EmptyText(), pool)
	require.NoError(t, err)
	_, old, err := textOf(*at, &pool)
	require.NoError(t, err)
	wire := newWirePool()
	got := changesetBetween(*at, old, parse("The quick red fox\njumps over\nthe **lazy** cat").cells(), "a.me", wire)
	u, err := changeset.Unpack(got)
	require.NoError(t, err)
	assert.Equal(t, "redcat", u.CharBank)
	assert.Empty(t, changesetBetween(*at, old, old, "a.me", newWirePool()))
}
