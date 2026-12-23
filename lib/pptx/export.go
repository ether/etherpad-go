// Package pptx writes a presentation as a PowerPoint file (PresentationML).
// It draws what the editor draws (ui/src/js/slides/render.ts): the same
// defaults for colours, sizes and alignment, so a deck looks alike in both.
package pptx

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"

	"github.com/ether/etherpad-go/lib/models/db"
	"github.com/ether/etherpad-go/lib/slides"
)

const (
	emuPerPx = 9525.0
	// The slide sizes PowerPoint opens.
	minSlideEmu = 914400.0
	maxSlideEmu = 51206400.0

	defaultFont = "Arial" // the editor's default is the system's font

	nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsR = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsP = "http://schemas.openxmlformats.org/presentationml/2006/main"

	relBase = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	ctBase  = "application/vnd.openxmlformats-officedocument.presentationml."
	header  = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	rootNS  = ` xmlns:a="` + nsA + `" xmlns:r="` + nsR + `" xmlns:p="` + nsP + `"`
	groupSp = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr>` +
		`<p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/><a:chOff x="0" y="0"/><a:chExt cx="0" cy="0"/></a:xfrm></p:grpSpPr>`
	clrMap = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`
)

type rel struct{ id, kind, target string }

func rels(rs ...rel) string {
	var b strings.Builder
	b.WriteString(header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for _, r := range rs {
		kind := r.kind
		if !strings.Contains(kind, "://") {
			kind = relBase + kind
		}
		fmt.Fprintf(&b, `<Relationship Id="%s" Type="%s" Target="%s"/>`, r.id, kind, r.target)
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

// writer holds what the parts of one file share.
type writer struct {
	deck  *slides.Deck
	scale float64 // EMU per slide px
	parts []part

	images func(hash string) (*db.SlidesAssetDB, error)
	media  map[string]string // hash -> name of the part, "" if there is none
	rels   []rel             // of the slide being written
}

type part struct{ name, contentType, body string }

// extensions are the image formats a deck holds.
var extensions = map[string]string{"image/png": "png", "image/jpeg": "jpeg", "image/gif": "gif"}

// image adds an image to the package, once for all slides, and names its
// part; "" if the deck has no such image.
func (w *writer) image(hash string) (string, error) {
	if name, ok := w.media[hash]; ok {
		return name, nil
	}
	a, err := w.images(hash)
	if err != nil {
		return "", err
	}
	name := ""
	if a != nil && extensions[a.Mime] != "" {
		name = fmt.Sprintf("image%d.%s", len(w.media)+1, extensions[a.Mime])
		w.add("ppt/media/"+name, "", string(a.Data))
	}
	w.media[hash] = name
	return name, nil
}

func (w *writer) add(name, contentType, body string) {
	w.parts = append(w.parts, part{name, contentType, body})
}

// Export writes the deck as a .pptx file. images returns an image of the
// deck by its hash, nil if there is none.
func Export(deck *slides.Deck, images func(hash string) (*db.SlidesAssetDB, error)) ([]byte, error) {
	w := &writer{deck: deck, scale: slideScale(deck.Width, deck.Height), images: images, media: map[string]string{}}

	hasNotes := false
	for _, s := range deck.Slides {
		hasNotes = hasNotes || !emptyText(&s.Notes)
	}

	var slideIds strings.Builder
	presRels := []rel{{"rId1", "slideMaster", "slideMasters/slideMaster1.xml"}, {"rId2", "theme", "theme/theme1.xml"}}
	if hasNotes {
		presRels = append(presRels, rel{"rId3", "notesMaster", "notesMasters/notesMaster1.xml"})
	}
	for i, s := range deck.Slides {
		n := i + 1
		rid := fmt.Sprintf("rId%d", 10+n)
		fmt.Fprintf(&slideIds, `<p:sldId id="%d" r:id="%s"/>`, 255+n, rid)
		presRels = append(presRels, rel{rid, "slide", fmt.Sprintf("slides/slide%d.xml", n)})

		w.rels = []rel{{"rId1", "slideLayout", "../slideLayouts/slideLayout1.xml"}}
		if !emptyText(&s.Notes) {
			w.rels = append(w.rels, rel{"rId2", "notesSlide", fmt.Sprintf("../notesSlides/notesSlide%d.xml", n)})
			w.add(fmt.Sprintf("ppt/notesSlides/notesSlide%d.xml", n), ctBase+"notesSlide+xml", w.notesSlide(s))
			w.add(fmt.Sprintf("ppt/notesSlides/_rels/notesSlide%d.xml.rels", n), "", rels(
				rel{"rId1", "notesMaster", "../notesMasters/notesMaster1.xml"},
				rel{"rId2", "slide", fmt.Sprintf("../slides/slide%d.xml", n)}))
		}
		body, err := w.slide(s)
		if err != nil {
			return nil, err
		}
		w.add(fmt.Sprintf("ppt/slides/slide%d.xml", n), ctBase+"slide+xml", body)
		w.add(fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", n), "", rels(w.rels...))
	}

	notesMasterId := ""
	if hasNotes {
		notesMasterId = `<p:notesMasterIdLst><p:notesMasterId r:id="rId3"/></p:notesMasterIdLst>`
		w.add("ppt/notesMasters/notesMaster1.xml", ctBase+"notesMaster+xml", notesMaster)
		w.add("ppt/notesMasters/_rels/notesMaster1.xml.rels", "", rels(rel{"rId1", "theme", "../theme/theme2.xml"}))
		w.add("ppt/theme/theme2.xml", "application/vnd.openxmlformats-officedocument.theme+xml", w.theme())
	}
	w.add("ppt/presentation.xml", ctBase+"presentation.main+xml", header+`<p:presentation`+rootNS+`>`+
		`<p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>`+notesMasterId+
		`<p:sldIdLst>`+slideIds.String()+`</p:sldIdLst>`+
		fmt.Sprintf(`<p:sldSz cx="%d" cy="%d"/>`, w.emu(float64(deck.Width)), w.emu(float64(deck.Height)))+
		`<p:notesSz cx="6858000" cy="9144000"/></p:presentation>`)
	w.add("ppt/_rels/presentation.xml.rels", "", rels(presRels...))
	w.add("ppt/slideMasters/slideMaster1.xml", ctBase+"slideMaster+xml", w.master())
	w.add("ppt/slideMasters/_rels/slideMaster1.xml.rels", "", rels(
		rel{"rId1", "slideLayout", "../slideLayouts/slideLayout1.xml"}, rel{"rId2", "theme", "../theme/theme1.xml"}))
	w.add("ppt/slideLayouts/slideLayout1.xml", ctBase+"slideLayout+xml", header+`<p:sldLayout`+rootNS+` type="titleOnly" preserve="1">`+
		`<p:cSld name="Title Only"><p:spTree>`+groupSp+w.titlePlaceholder()+`</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sldLayout>`)
	w.add("ppt/slideLayouts/_rels/slideLayout1.xml.rels", "", rels(rel{"rId1", "slideMaster", "../slideMasters/slideMaster1.xml"}))
	w.add("ppt/theme/theme1.xml", "application/vnd.openxmlformats-officedocument.theme+xml", w.theme())
	w.add("docProps/core.xml", "application/vnd.openxmlformats-package.core-properties+xml", header+
		`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>`+esc(deck.Title)+`</dc:title></cp:coreProperties>`)
	w.add("_rels/.rels", "", rels(rel{"rId1", "officeDocument", "ppt/presentation.xml"},
		rel{"rId2", "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties", "docProps/core.xml"}))
	return w.zip()
}

func (w *writer) zip() ([]byte, error) {
	var types strings.Builder
	types.WriteString(header + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
		`<Default Extension="png" ContentType="image/png"/><Default Extension="jpeg" ContentType="image/jpeg"/><Default Extension="gif" ContentType="image/gif"/>`)
	for _, p := range w.parts {
		if p.contentType != "" {
			fmt.Fprintf(&types, `<Override PartName="/%s" ContentType="%s"/>`, p.name, p.contentType)
		}
	}
	types.WriteString(`</Types>`)

	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, p := range append([]part{{name: "[Content_Types].xml", body: types.String()}}, w.parts...) {
		f, err := z.Create(p.name)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write([]byte(p.body)); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// slideScale is how many EMU a px gets: 9525 (96 dpi), or what brings a very
// large or small slide into the sizes PowerPoint opens.
func slideScale(width, height int) float64 {
	big, small := float64(max(width, height, 1)), float64(max(min(width, height), 1))
	scale := emuPerPx
	if small*scale < minSlideEmu {
		scale = minSlideEmu / small
	}
	if big*scale > maxSlideEmu {
		scale = maxSlideEmu / big
	}
	return scale
}

func (w *writer) titlePlaceholder() string {
	return `<p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr>` +
		`<p:spPr>` + w.frame(float64(w.deck.Width)*0.06, float64(w.deck.Height)*0.06, float64(w.deck.Width)*0.88, float64(w.deck.Height)*0.14, 0) +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` +
		`<p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:endParaRPr lang="en-US"/></a:p></p:txBody></p:sp>`
}

func (w *writer) master() string {
	return header + `<p:sldMaster` + rootNS + `><p:cSld>` + background(or(w.deck.Theme.Background, "#ffffff")) +
		`<p:spTree>` + groupSp + w.titlePlaceholder() + `</p:spTree></p:cSld>` + clrMap +
		`<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst>` +
		`<p:txStyles><p:titleStyle/><p:bodyStyle/><p:otherStyle/></p:txStyles></p:sldMaster>`
}

func (w *writer) theme() string {
	t := w.deck.Theme
	color := func(tag, c string) string {
		hex, _ := parseColor(c)
		return `<a:` + tag + `><a:srgbClr val="` + hex + `"/></a:` + tag + `>`
	}
	font := `<a:latin typeface="` + esc(w.font("")) + `"/><a:ea typeface=""/><a:cs typeface=""/>`
	fill := `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	line := `<a:ln w="9525">` + fill + `</a:ln>`
	effect := `<a:effectStyle><a:effectLst/></a:effectStyle>`
	return header + `<a:theme xmlns:a="` + nsA + `" name="Etherpad"><a:themeElements><a:clrScheme name="Etherpad">` +
		color("dk1", or(t.TextColor, "#1a2230")) + color("lt1", or(opaque(t.Background), "#ffffff")) + color("dk2", "#334155") + color("lt2", "#e2e8f0") +
		color("accent1", or(opaque(t.Accent), "#4a6cf7")) + color("accent2", "#1f9d6b") + color("accent3", "#e8a33d") + color("accent4", "#d64550") +
		color("accent5", "#9b6cf0") + color("accent6", "#2ba5b8") + color("hlink", "#2563eb") + color("folHlink", "#7c3aed") +
		`</a:clrScheme><a:fontScheme name="Etherpad"><a:majorFont>` + font + `</a:majorFont><a:minorFont>` + font + `</a:minorFont></a:fontScheme>` +
		`<a:fmtScheme name="Etherpad"><a:fillStyleLst>` + strings.Repeat(fill, 3) + `</a:fillStyleLst><a:lnStyleLst>` + strings.Repeat(line, 3) +
		`</a:lnStyleLst><a:effectStyleLst>` + strings.Repeat(effect, 3) + `</a:effectStyleLst><a:bgFillStyleLst>` + strings.Repeat(fill, 3) +
		`</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`
}

const notesMaster = header + `<p:notesMaster` + rootNS + `><p:cSld><p:bg><p:bgPr><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill><a:effectLst/></p:bgPr></p:bg><p:spTree>` + groupSp +
	`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr>` +
	`<p:spPr><a:xfrm><a:off x="685800" y="1143000"/><a:ext cx="5486400" cy="3086100"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/><a:ln w="12700"><a:solidFill><a:prstClr val="black"/></a:solidFill></a:ln></p:spPr></p:sp>` +
	`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr>` +
	`<p:spPr><a:xfrm><a:off x="685800" y="4400550"/><a:ext cx="5486400" cy="3600450"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` +
	`<p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:endParaRPr lang="en-US"/></a:p></p:txBody></p:sp>` +
	`</p:spTree></p:cSld>` + clrMap + `<p:notesStyle><a:lvl1pPr><a:defRPr sz="1200"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:defRPr></a:lvl1pPr></p:notesStyle></p:notesMaster>`

func (w *writer) notesSlide(s *slides.Slide) string {
	return header + `<p:notes` + rootNS + `><p:cSld><p:spTree>` + groupSp +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/>` +
		`<p:txBody><a:bodyPr/><a:lstStyle/>` + w.paragraphs(&s.Notes, "", "", 0) + `</p:txBody></p:sp>` +
		`</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:notes>`
}
