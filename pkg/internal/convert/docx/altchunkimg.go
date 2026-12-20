package docx

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// chunkPicturePrefix starts the keys of the pictures an HTML chunk
// carries in data: URLs, in place of a relationship id: a NUL, which no
// XML attribute holds, so no relationship id of a document names one.
const chunkPicturePrefix = "\x00html-picture-"

// placeholderLine is the width, in EMUs, of the edge of the box Word
// prints in place of a picture it cannot show: a quarter of a point.
const placeholderLine = 3175

// chunkPictureFormats are the media types of the data: URLs an HTML
// chunk's pictures are read from, and the format each must sniff as.
var chunkPictureFormats = map[string]string{
	"image/png": "png", "image/jpeg": "jpeg", "image/jpg": "jpeg", "image/pjpeg": "jpeg", "image/gif": "gif",
}

// image converts the img element n of an HTML chunk: a picture its src
// carries as a base64 data: URL of a PNG, JPEG or GIF, inline where it
// stands, as Word imports it. It is as wide and high as the img's width
// and height attributes say, one scaled to keep the picture's
// proportions when the other is not given, else the picture's pixels at
// 96 to the inch; Word's import leaves a CSS width or height aside. A
// picture of a src of any other URL, or that does not decode, is left out
// with a warning: no URL is fetched. Word prints a white box edged by a
// hairline in its place, which litho draws where the width and height
// attributes size it.
//
// The picture's bytes come from the chunk, itself at most
// [maxChunkBytes]; its pixels are checked against the conversion's
// memory budget as a DOCX picture's are, and it counts towards
// [limits.MaxConvertPictures]. A data: URL met again is decoded once.
//
// # Corpus evidence
//
//   - probe, docx: Word prints a 1-pixel PNG of width="48"
//     height="48" as a 36-point square at the left margin, the text after
//     it starting at its right edge.
//   - probe, docx: altchunk-edges.docx, printed by Word for the web: a
//     PNG of 64 by 32 pixels prints 48 by 24 points with no size given
//     and with style="width:96px" alike; a GIF of width="20" height="10"
//     prints 15 by 7.5 points; in "A <img ...> B" the picture starts at
//     83.7 points, past "A" and the space after it, and the line is
//     70.8 points wide.
//   - probe, docx: altchunk-edges.docx: an img of width="48"
//     height="48" whose src is an https: URL, and one whose data: URL
//     does not decode, each print a white 36-point box edged by a
//     quarter-point black line, a 52.5-point line around it.
func (hb *htmlBody) image(n *dom.Node) {
	src := strings.TrimSpace(attrOf(n, "src"))
	if src == "" {
		return
	}
	pic, key := hb.d.chunkPicture(src)
	w, wok := pixelsAttr(attrOf(n, "width"))
	h, hok := pixelsAttr(attrOf(n, "height"))
	if pic == nil && (!wok || !hok) {
		return
	}
	el := func(space, local string, kv ...string) *ooxml.Element {
		hb.n++
		if hb.n > maxChunkElements {
			hb.full = true
		}
		e := &ooxml.Element{Space: space, Local: local}
		for i := 0; i+1 < len(kv); i += 2 {
			e.Attrs = append(e.Attrs, xml.Attr{Name: xml.Name{Local: kv[i]}, Value: kv[i+1]})
		}
		return e
	}
	emu := func(v float64) string {
		// fits int64: clamped to the longest page side.
		return strconv.FormatInt(int64(math.Round(max(0, min(v, office.MaxPageSide))*12700)), 10)
	}
	width, height := w, h
	var data *ooxml.Element
	if pic == nil {
		data = with(el(ooxml.NSA, "graphicData", "uri", ooxml.NSWPS),
			with(el(ooxml.NSWPS, "wsp"), el(ooxml.NSWPS, "cNvSpPr"),
				with(el(ooxml.NSWPS, "spPr"),
					with(el(ooxml.NSA, "xfrm"), el(ooxml.NSA, "off", "x", "0", "y", "0"), el(ooxml.NSA, "ext", "cx", emu(width), "cy", emu(height))),
					with(el(ooxml.NSA, "prstGeom", "prst", "rect"), el(ooxml.NSA, "avLst")),
					with(el(ooxml.NSA, "solidFill"), el(ooxml.NSA, "srgbClr", "val", "FFFFFF")),
					with(el(ooxml.NSA, "ln", "w", strconv.Itoa(placeholderLine)), with(el(ooxml.NSA, "solidFill"), el(ooxml.NSA, "srgbClr", "val", "000000")))),
				el(ooxml.NSWPS, "bodyPr")))
	} else {
		switch {
		case wok && hok:
		case wok && pic.Width > 0:
			height = w * pic.Height / pic.Width
		case hok && pic.Height > 0:
			width = h * pic.Width / pic.Height
		default:
			width, height = pic.Width, pic.Height
		}
		blip := el(ooxml.NSA, "blip")
		blip.Attrs = append(blip.Attrs, xml.Attr{Name: xml.Name{Space: ooxml.NSR, Local: "embed"}, Value: key})
		data = with(el(ooxml.NSA, "graphicData", "uri", ooxml.NSPic),
			with(el(ooxml.NSPic, "pic"), with(el(ooxml.NSPic, "blipFill"), blip),
				with(el(ooxml.NSPic, "spPr"), with(el(ooxml.NSA, "xfrm"), el(ooxml.NSA, "ext", "cx", emu(width), "cy", emu(height))))))
	}
	inline := with(el(ooxml.NSWP, "inline"),
		el(ooxml.NSWP, "extent", "cx", emu(width), "cy", emu(height)),
		el(ooxml.NSWP, "docPr", "id", "1", "name", "Picture", "descr", attrOf(n, "alt")),
		with(el(ooxml.NSA, "graphic"), data))
	if hb.cur == nil {
		hb.para(nil, nil)
	} else if hb.space && len(hb.cur.Children) > 1 {
		// The white space before the picture separates it from the text.
		with(hb.cur, hb.textRun(" ", hb.run))
	}
	with(hb.cur, with(hb.el("r"), with(hb.el("drawing"), inline)))
	hb.space = false
}

// chunkPicture returns the picture of the data: URL src of an HTML chunk
// and the key it is drawn by, nil with a warning when src is another URL
// or does not decode.
func (d *document) chunkPicture(src string) (*layout.Picture, string) {
	head, payload, ok := strings.Cut(src, ",")
	scheme, mediaType, _ := strings.Cut(head, ":")
	if !strings.EqualFold(strings.TrimSpace(scheme), "data") || !ok {
		d.warn(warn.PictureMissing, warn.Omitted, "a picture of an imported HTML chunk is left out: only data: URLs are read, no URL is fetched")
		return nil, ""
	}
	params := strings.Split(mediaType, ";")
	format, known := chunkPictureFormats[strings.ToLower(strings.TrimSpace(params[0]))]
	base64ed := strings.EqualFold(strings.TrimSpace(params[len(params)-1]), "base64")
	if !known || !base64ed {
		d.warn(warn.PictureFormatUnsupported, warn.Omitted, "a picture of an imported HTML chunk is left out: only base64 data: URLs of PNG, JPEG and GIF pictures are read")
		return nil, ""
	}
	sum := sha256.Sum256([]byte(payload))
	key := chunkPicturePrefix + hex.EncodeToString(sum[:])
	if pic, ok := d.pictures[key]; ok {
		return pic, key
	}
	if len(d.pictures) >= limits.MaxConvertPictures {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("pictures past %d are not drawn", limits.MaxConvertPictures))
		return nil, ""
	}
	d.pictures[key] = nil
	// White space may break a data: URL in an attribute.
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' {
			return -1
		}
		return r
	}, payload)
	data, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(clean, "="))
	}
	if err != nil {
		d.warn(warn.PictureUnreadable, warn.Omitted, "a picture of an imported HTML chunk is left out: its data: URL is not base64")
		return nil, ""
	}
	if got := ooxml.PictureFormat(data); got != format {
		d.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a picture of an imported HTML chunk is left out: its data: URL names %s and holds %s", format, cmp.Or(got, "an unknown format")))
		return nil, ""
	}
	pic, note, err := ooxml.DecodePicture(d.ctx, data, d.fonts, "an HTML chunk's picture")
	if err != nil {
		switch {
		case d.stop(err):
		case errors.Is(err, ooxml.ErrUnsupportedPicture):
			d.warn(warn.PictureFormatUnsupported, warn.Omitted, fmt.Sprintf("a picture of an imported HTML chunk is left out: %v", err))
		default:
			d.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a picture of an imported HTML chunk does not decode: %v", err))
		}
		return nil, ""
	}
	if note != "" {
		d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("a picture of an imported HTML chunk is drawn reduced: %s", note))
	}
	d.pictures[key] = pic
	return pic, key
}

// pixelsAttr returns the length in points of the HTML dimension v, a
// number of CSS pixels (HTML Standard, 2.3.4.4), and whether v is one: a
// percentage or no number is not. It is clamped to the longest page
// side.
func pixelsAttr(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	end := strings.IndexFunc(v, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	if end < 0 {
		end = len(v)
	}
	if end < len(v) && v[end] == '%' {
		return 0, false
	}
	px, err := strconv.ParseFloat(v[:end], 64)
	if err != nil || px <= 0 {
		return 0, false
	}
	return min(px*0.75, office.MaxPageSide), true
}
