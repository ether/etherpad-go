package pptx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"image"
	"image/png"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/models/db"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// run is a stretch of text with attributes.
type run struct {
	text  string
	attrs [][2]string
}

func atext(t *testing.T, d *slides.Deck, runs ...run) *apool.AText {
	t.Helper()
	text, attribs := "", ""
	for _, r := range runs {
		m := changeset.FromString("", &d.Pool)
		for _, a := range r.attrs {
			m.Set(a[0], a[1])
		}
		op := changeset.NewOp(nil)
		op.OpCode, op.Attribs = "+", m.String()
		op.Chars, op.Lines = len([]rune(r.text)), strings.Count(r.text, "\n")
		text += r.text
		attribs += op.String()
	}
	return &apool.AText{Text: text, Attribs: attribs}
}

// photo names the one image there is; picture is it.
var photo = strings.Repeat("ab", 32)

func picture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

func TestImages(t *testing.T) {
	d := slides.NewDeck()
	img := func(id, asset string) *slides.Element {
		return &slides.Element{Id: id, Type: slides.TypeImage, X: 100, Y: 50, W: 400, H: 200, Rot: 90, Asset: asset, Alt: `Ein "Foto"`}
	}
	d.Slides[0].Elements = []*slides.Element{img("a", photo), img("b", photo), img("c", strings.Repeat("0", 64))}
	second := slides.NewSlide("s2", "blank", d.Width, d.Height)
	second.Elements = []*slides.Element{img("d", photo)}
	d.Slides = append(d.Slides, second)
	parts := export(t, d)

	assert.Equal(t, string(picture(t)), parts["ppt/media/image1.png"])
	assert.NotContains(t, parts, "ppt/media/image2.png", "each image is in the file once")
	first := parts["ppt/slides/slide1.xml"]
	assert.Equal(t, 2, strings.Count(first, "<p:pic>"))
	assert.Contains(t, first, `descr="Ein &#34;Foto&#34;"`)
	assert.Contains(t, first, `<a:xfrm rot="5400000"><a:off x="952500" y="476250"/><a:ext cx="3810000" cy="1905000"/>`)
	assert.Contains(t, first, "E5E8EC", "an image that is gone leaves its box")
	for _, n := range []string{"1", "2"} {
		assert.Equal(t, 1, strings.Count(parts["ppt/slides/_rels/slide"+n+".xml.rels"], `Target="../media/image1.png"`))
	}
}

func sampleDeck(t *testing.T) *slides.Deck {
	d := slides.NewDeck()
	d.Title = `Q3 <Bericht> & "Zahlen"`
	d.Theme = slides.Theme{Accent: "#2563eb", TextColor: "#1f2937", Font: "Inter, sans-serif"}
	d.Slides[0].Elements[0].Text = atext(t, d, run{"Bericht ", nil}, run{"Q3 😀", [][2]string{{"bold", "true"}, {"underline", "true"}}}, run{"\nzweite <Zeile>\n", nil})
	d.Slides[0].Notes = *atext(t, d, run{"Begrüßung & los\n", nil})

	s := slides.NewSlide("s2", "title-content", d.Width, d.Height)
	s.Background = "#fef3c7"
	s.Elements[0].Text = atext(t, d, run{"Formen\n", nil})
	bullet := func(level string) [][2]string { return [][2]string{{"list", level}, {"lmkr", "1"}} }
	s.Elements[1].Text = atext(t, d, run{"*", bullet("bullet1")}, run{"eins\n", nil}, run{"*", bullet("bullet2")}, run{"darunter\n", nil},
		run{"\n", nil}, run{"*", bullet("number1")}, run{"nummeriert\n", nil})
	for i, shape := range slides.Shapes {
		e := &slides.Element{Id: shape, Type: slides.TypeShape, Shape: shape, X: 700 + float64(i%4)*290, Y: 280 + float64(i/4)*260, W: 260, H: 220,
			Text: atext(t, d, run{shape + "\n", nil}), FontSize: 24, Color: "#ffffff"}
		if shape == "callout" {
			e.Rot, e.Fill, e.Stroke, e.StrokeWidth = 20, "#d6455080", "#000", 6
		}
		s.Elements = append(s.Elements, e)
	}
	s.Elements = append(s.Elements, &slides.Element{Id: "pfeil", Type: slides.TypeLine, Shape: "arrow", X: 1100, Y: 900, W: 500, H: 20, Rot: -30, StrokeWidth: 8, Stroke: "#1f9d6b"})
	hidden := slides.NewSlide("s3", "blank", d.Width, d.Height)
	hidden.Hidden = true
	d.Slides = append(d.Slides, s, hidden)
	return d
}

func export(t *testing.T, d *slides.Deck) map[string]string {
	t.Helper()
	data, err := Export(d, func(hash string) (*db.SlidesAssetDB, error) {
		if hash != photo {
			return nil, nil
		}
		return &db.SlidesAssetDB{Hash: hash, Mime: "image/png", Data: picture(t)}, nil
	})
	require.NoError(t, err)
	if out := os.Getenv("PPTX_OUT"); out != "" {
		require.NoError(t, os.WriteFile(out, data, 0o600))
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	parts := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		require.NoError(t, err)
		body, err := io.ReadAll(r)
		require.NoError(t, err)
		parts[f.Name] = string(body)
	}
	return parts
}

func TestPackageIsConsistent(t *testing.T) {
	parts := export(t, sampleDeck(t))
	target := regexp.MustCompile(`Target="([^"]+)"`)
	for name, body := range parts {
		if strings.HasPrefix(name, "ppt/media/") {
			continue
		}
		dec := xml.NewDecoder(strings.NewReader(body))
		for {
			if _, err := dec.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s is not well-formed: %v", name, err)
			}
		}
		if strings.HasSuffix(name, ".rels") {
			base := path.Dir(path.Dir(name))
			for _, m := range target.FindAllStringSubmatch(body, -1) {
				assert.Contains(t, parts, path.Join(base, m[1]), name)
			}
		} else if name != "[Content_Types].xml" {
			assert.Contains(t, parts["[Content_Types].xml"], `PartName="/`+name+`"`)
		}
	}
}

func TestSlidesSayWhatTheEditorShows(t *testing.T) {
	parts := export(t, sampleDeck(t))
	first, second := parts["ppt/slides/slide1.xml"], parts["ppt/slides/slide2.xml"]

	assert.Contains(t, first, `<p:ph type="title"/>`)
	assert.Contains(t, first, `<a:rPr lang="en-US" sz="6000" b="1" u="sng" dirty="0">`, "80 px are 60 pt")
	assert.Contains(t, first, `<a:t>Q3 😀</a:t>`)
	assert.Contains(t, first, `<a:t>zweite &lt;Zeile&gt;</a:t>`)
	assert.Contains(t, first, `typeface="Inter"`)
	assert.NotContains(t, first, `name="subtitle"`, "an empty layout box is left out")
	assert.Contains(t, parts["ppt/notesSlides/notesSlide1.xml"], `Begrüßung &amp; los`)
	assert.NotContains(t, parts, "ppt/notesSlides/notesSlide2.xml")

	assert.Contains(t, second, `<a:srgbClr val="FEF3C7"/>`)
	assert.Contains(t, second, `<a:buChar char="•"/></a:pPr><a:r>`)
	assert.Contains(t, second, `lvl="1"`)
	assert.Contains(t, second, `<a:buAutoNum type="arabicPeriod"/>`)
	assert.NotContains(t, second, `<a:t>*`, "the list marker is no text")
	assert.Contains(t, second, `prst="wedgeRectCallout"`)
	assert.Contains(t, second, `<a:srgbClr val="D64550"><a:alpha val="50196"/></a:srgbClr>`)
	assert.Contains(t, second, `rot="19800000"`, "-30 degrees")
	assert.Contains(t, second, `<a:tailEnd type="triangle"/>`)

	assert.Contains(t, parts["ppt/slides/slide3.xml"], ` show="0"`)
	assert.Contains(t, parts["ppt/presentation.xml"], `<p:sldSz cx="18288000" cy="10287000"/>`)
	assert.Contains(t, parts["docProps/core.xml"], `Q3 &lt;Bericht&gt; &amp; &#34;Zahlen&#34;`)
}

func TestSlideSizesPowerPointOpens(t *testing.T) {
	for _, size := range [][2]int{{100, 100}, {1920, 1080}, {10000, 10000}, {10000, 100}} {
		s := slideScale(size[0], size[1])
		assert.LessOrEqual(t, float64(max(size[0], size[1]))*s, maxSlideEmu+1)
		if size[0] == size[1] || size[0] == 1920 {
			assert.GreaterOrEqual(t, float64(min(size[0], size[1]))*s, minSlideEmu-1)
		}
	}
}

func TestParseColor(t *testing.T) {
	for in, want := range map[string]struct {
		hex   string
		alpha float64
	}{"#abc": {"AABBCC", 1}, "#abcf": {"AABBCC", 1}, "#112233": {"112233", 1}, "#11223300": {"112233", 0}, "transparent": {"000000", 0},
		"#1": {"000000", 0}, "#zzzzzz": {"000000", 0}, "red": {"000000", 0}} {
		hex, alpha := parseColor(in)
		assert.Equal(t, want.hex, hex, in)
		assert.InDelta(t, want.alpha, alpha, 0.001, in)
	}
}
