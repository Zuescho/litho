package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/internal/imagetest"
)

// TestConvert_PNGPictureKeepsItsScanlines converts, for each converter
// that reads a picture's file, a document holding an 8-bit RGB PNG, and
// checks that the PDF holds the file's IDAT data as it is and that the
// image decodes to the pixels image/png decodes the file to.
func TestConvert_PNGPictureKeepsItsScanlines(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	rgb := image.NewRGBA(image.Rect(0, 0, 90, 40))
	palette := image.NewPaletted(rgb.Rect, color.Palette{color.RGBA{0xFF, 0, 0, 0xFF}, color.RGBA{0, 0x80, 0, 0xFF}, color.RGBA{0, 0, 0xFF, 0xFF}})
	for y := range 40 {
		for x := range 90 {
			rgb.SetRGBA(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y * 6), B: uint8(x ^ y), A: 0xFF}) //nolint:gosec // G115: each value is below 256
			palette.SetColorIndex(x, y, uint8((x/7+y/5)%3))                                           //nolint:gosec // G115: the index is below 3
		}
	}
	gray := image.NewGray(rgb.Rect)
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 7 % 251) //nolint:gosec // G115: the value is below 256
	}
	for kind, pic := range map[string]image.Image{"rgb": rgb, "palette": palette, "gray": gray} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			pngPictureKept(t, fonts, pic)
		})
	}
}

// pngPictureKept converts pic as a PNG file in a document of each
// converter and checks what [TestConvert_PNGPictureKeepsItsScanlines]
// states.
func pngPictureKept(t *testing.T, fonts ConvertOption, pic image.Image) {
	var file bytes.Buffer
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	data := file.Bytes()
	idat := pngIDAT(t, data)
	embedded := base64.StdEncoding.EncodeToString(data)
	img := `<draw:image><office:binary-data>` + embedded + `</office:binary-data></draw:image>`
	frame := `<draw:frame svg:x="1cm" svg:y="1cm" svg:width="2cm" svg:height="1cm">` + img + `</draw:frame>`
	for name, conv := range map[string]func() *Conversion{
		"html": func() *Conversion {
			return FromHTML(strings.NewReader(`<img src="a.png" alt="">`), fonts, WithResources(fstest.MapFS{"a.png": {Data: data}}))
		},
		"docx": func() *Conversion { return FromDOCX(bytes.NewReader(pngPictureDOCX(t, data)), fonts) },
		"odt": func() *Conversion {
			return FromODT(strings.NewReader(wordODT("", `<text:p><draw:frame text:anchor-type="as-char" svg:width="2cm" svg:height="1cm">`+img+`</draw:frame></text:p>`)), fonts)
		},
		"ods": func() *Conversion {
			return FromODS(strings.NewReader(flatODF("spreadsheet", "", "", `<office:spreadsheet><table:table table:name="S"><table:shapes>`+frame+`</table:shapes>`+
				`<table:table-row><table:table-cell office:value-type="float" office:value="1"><text:p>1</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet>`)), fonts)
		},
		"odp": func() *Conversion {
			return FromODP(strings.NewReader(flatODF("presentation", pageLayout("PM1", "28cm", "21cm", ""),
				`<style:master-page style:name="Default" style:page-layout-name="PM1"/>`,
				`<office:presentation><draw:page draw:name="S1" draw:master-page-name="Default">`+frame+`</draw:page></office:presentation>`)), fonts)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if _, err := conv().WriteTo(context.Background(), &out); err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(out.Bytes(), idat) {
				t.Error("the PDF does not hold the PNG's IDAT data")
			}
			r, err := Open(context.Background(), bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			images, err := r.ExtractImages(context.Background(), 1)
			if err != nil || len(images) != 1 {
				t.Fatalf("%d images, %v", len(images), err)
			}
			got, err := images[0].Decode(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for y := range 40 {
				for x := range 90 {
					if a, b := color.NRGBAModel.Convert(got.At(x, y)), color.NRGBAModel.Convert(pic.At(x, y)); a != b {
						t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, a, b)
					}
				}
			}
		})
	}
}

// pngIDAT returns the data of the IDAT chunks of the PNG file data, joined.
func pngIDAT(t *testing.T, data []byte) []byte {
	t.Helper()
	var out []byte
	for i := 8; i+12 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[i:]))
		if string(data[i+4:i+8]) == "IDAT" {
			out = append(out, data[i+8:i+8+n]...)
		}
		i += 12 + n
	}
	if len(out) == 0 {
		t.Fatal("no IDAT chunk")
	}
	return out
}

// pngPictureDOCX returns a DOCX of one paragraph holding the PNG file data
// as an inline picture.
func pngPictureDOCX(t *testing.T, data []byte) []byte {
	t.Helper()
	ns := `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"` +
		` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"` +
		` xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"`
	return zipParts(t, map[string]string{
		"[Content_Types].xml": `<Types ` + ctNS + `>` + ctXML + `<Default Extension="png" ContentType="image/png"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":                  `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rIda" Type="` + relR + `image" Target="media/a.png"/></Relationships>`,
		"word/document.xml": `<w:document ` + ns + `><w:body><w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="1" name="p"/>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic>` +
			`<pic:nvPicPr><pic:cNvPr id="1" name="a.png"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="rIda"/></pic:blipFill>` +
			`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic>` +
			`</wp:inline></w:drawing></w:r></w:p></w:body></w:document>`,
		"word/media/a.png": string(data),
	})
}

// TestConvert_PNGPictureKeepsItsProfile converts an RGB PNG that embeds an
// ICC profile as an HTML picture and as an image file: the PDF holds the
// file's IDAT data as it is, read through the profile as an ICCBased
// colour space.
func TestConvert_PNGPictureKeepsItsProfile(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	pic := image.NewRGBA(image.Rect(0, 0, 80, 30))
	for y := range 30 {
		for x := range 80 {
			pic.SetRGBA(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 8), B: 90, A: 0xFF}) //nolint:gosec // G115: each value is below 256
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	data := imagetest.WithPNGChunks(file.Bytes(), imagetest.PNGChunk{Type: "iCCP", Data: imagetest.ICCP(imagetest.ICCProfile("RGB ", 2))})
	idat := pngIDAT(t, data)
	for name, conv := range map[string]func() *Conversion{
		"html": func() *Conversion {
			return FromHTML(strings.NewReader(`<img src="a.png" alt="">`), fonts, WithResources(fstest.MapFS{"a.png": {Data: data}}))
		},
		"image": func() *Conversion { return FromImage(bytes.NewReader(data), fonts) },
	} {
		var out bytes.Buffer
		if _, err := conv().WriteTo(context.Background(), &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Contains(out.Bytes(), idat) || !bytes.Contains(out.Bytes(), []byte("/ICCBased")) {
			t.Errorf("%s: the PDF does not hold the PNG's IDAT data under its profile", name)
		}
	}
}
