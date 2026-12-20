package pdf

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// noiseJPEG returns a w by h JPEG of noise, which no compression of the
// package shrinks: a photograph's worth of bytes.
func noiseJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	r := rand.New(rand.NewPCG(3, 4))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.UintN(256)) //nolint:gosec // G115: below 256
	}
	img.Set(0, 0, color.RGBA{A: 0xFF})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jpegPictureDOCX returns a DOCX of one paragraph holding the JPEG file
// data as an inline picture.
func jpegPictureDOCX(t *testing.T, data []byte) []byte {
	t.Helper()
	ns := `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"` +
		` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"` +
		` xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"`
	return zipParts(t, map[string]string{
		"[Content_Types].xml": `<Types ` + ctNS + `>` + ctXML + `<Default Extension="jpeg" ContentType="image/jpeg"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":                  `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rIda" Type="` + relR + `image" Target="media/a.jpeg"/></Relationships>`,
		"word/document.xml": `<w:document ` + ns + `><w:body><w:p><w:r><w:t>A photograph.</w:t></w:r></w:p><w:p><w:r><w:drawing><wp:inline><wp:extent cx="3810000" cy="3810000"/><wp:docPr id="1" name="p"/>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic>` +
			`<pic:nvPicPr><pic:cNvPr id="1" name="a.jpeg"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="rIda"/></pic:blipFill>` +
			`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="3810000" cy="3810000"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic>` +
			`</wp:inline></w:drawing></w:r></w:p></w:body></w:document>`,
		"word/media/a.jpeg": string(data),
	})
}

// jpegPictureODT returns an ODT of one paragraph holding the JPEG file
// data as a picture of its package.
func jpegPictureODT(t *testing.T, data []byte) []byte {
	t.Helper()
	ns := `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" ` +
		`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" ` +
		`xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" office:version="1.3"`
	return zipParts(t, map[string]string{
		"mimetype": "application/vnd.oasis.opendocument.text",
		"META-INF/manifest.xml": `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.3">` +
			`<manifest:file-entry manifest:full-path="/" manifest:version="1.3" manifest:media-type="application/vnd.oasis.opendocument.text"/>` +
			`<manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>` +
			`<manifest:file-entry manifest:full-path="Pictures/a.jpg" manifest:media-type="image/jpeg"/></manifest:manifest>`,
		"content.xml": `<office:document-content ` + ns + `><office:body><office:text><text:p>A photograph.</text:p><text:p>` +
			`<draw:frame text:anchor-type="as-char" svg:width="10cm" svg:height="10cm"><draw:image xlink:href="Pictures/a.jpg"/></draw:frame>` +
			`</text:p></office:text></office:body></office:document-content>`,
		"Pictures/a.jpg": string(data),
	})
}

// convertPeak converts src as format with opts, and returns the PDF and
// the peak of its memory account.
func convertPeak(t *testing.T, format testFormat, src []byte, opts ...ConvertOption) ([]byte, int64, error) {
	t.Helper()
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var out bytes.Buffer
	_, err := fromFormat(format, bytes.NewReader(src), append(opts, WithConvertLogger(logger))...).WriteTo(context.Background(), &out)
	m := regexp.MustCompile(`convert: memory account" peak=(\d+)`).FindStringSubmatch(log.String())
	if m == nil {
		t.Fatalf("no memory account in the log:\n%s", log.String())
	}
	peak, perr := strconv.ParseInt(m[1], 10, 64)
	if perr != nil {
		t.Fatal(perr)
	}
	return out.Bytes(), peak, err
}

// TestConvert_PackageSourceCostsWhatItParses pins that a package source
// costs the memory budget what the conversion parses of it, not its bytes:
// past a sixty-fourth of [models.Limits.MaxConvertMemoryBytes] it lies in
// a temp file and its parts inflate from there. A DOCX and an ODT of a
// 1.4 MB photograph convert under a budget that holding the file and the
// photograph would pass, to the bytes the default budget writes.
func TestConvert_PackageSourceCostsWhatItParses(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	photo := noiseJPEG(t, 1100, 1100)
	for name, tc := range map[string]struct {
		format testFormat
		src    []byte
	}{
		"docx": {formatDOCX, jpegPictureDOCX(t, photo)},
		"odt":  {formatODT, jpegPictureODT(t, photo)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, full, err := convertPeak(t, tc.format, tc.src, WithConvertFontDirs(dir))
			if err != nil {
				t.Fatal(err)
			}
			// Under the default budget the source stays in memory: the
			// account holds it and the photograph the file keeps.
			if full < int64(len(tc.src)+len(photo)) {
				t.Fatalf("peak %d bytes under the default budget, want the source and the photograph, %d", full, len(tc.src)+len(photo))
			}
			limit := full - int64(len(photo))/2
			got, low, err := convertPeak(t, tc.format, tc.src, WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit}))
			if err != nil {
				t.Fatalf("under %d bytes: %v (the default budget peaks at %d)", limit, err, full)
			}
			t.Logf("%d-byte source: peak %d bytes under the default budget, %d under %d", len(tc.src), full, low, limit)
			if !bytes.Equal(got, want) {
				t.Errorf("under %d bytes: %d bytes of PDF, not the %d the default budget writes", limit, len(got), len(want))
			}
		})
	}
}

// TestConvert_PackageSourceInATempFileWritesTheSameBytes pins that where a
// package source lies changes no byte of the output: every package format
// converts to the same PDF with its source in memory and in a temp file.
func TestConvert_PackageSourceInATempFileWritesTheSameBytes(t *testing.T) {
	if raceEnabled {
		t.Skip("runs each conversion in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	dir := convertFontDir(t)
	photo := noiseJPEG(t, 64, 64)
	for name, tc := range map[string]struct {
		format testFormat
		src    []byte
	}{
		"docx": {formatDOCX, jpegPictureDOCX(t, photo)},
		"odt":  {formatODT, jpegPictureODT(t, photo)},
		"xlsx": {formatXLSX, testXLSX(t)},
		"pptx": {formatPPTX, slidesPPTX(t, 3)},
		"ods":  {formatODS, []byte(testODS("", "", "", 2))},
		"odp":  {formatODP, []byte(testODP("28cm", "21cm"))},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var outs [2][]byte
			for i, hold := range []int64{-1, 1} {
				var out bytes.Buffer
				_, err := fromFormat(tc.format, bytes.NewReader(tc.src), WithConvertFontDirs(dir), withSpool(hold), WithConvertTempDir(t.TempDir())).WriteTo(context.Background(), &out)
				if err != nil {
					t.Fatalf("hold %d: %v", hold, err)
				}
				outs[i] = out.Bytes()
			}
			if !bytes.Equal(outs[0], outs[1]) {
				t.Errorf("the source in a temp file writes %d bytes, %d in memory", len(outs[1]), len(outs[0]))
			}
		})
	}
}

// TestConvert_PackageInputCapCountsWhatIsParsed pins what
// [models.Limits.MaxConvertInputBytes] bounds of a package: the compressed
// bytes of the parts the conversion parses, not the pictures beside them.
// A DOCX whose weight is a photograph converts under a cap far below its
// size, to the bytes the default cap writes, held in memory or in a temp
// file; under a cap below its XML it fails with [ErrConvertInputTooLarge].
func TestConvert_PackageInputCapCountsWhatIsParsed(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	src := jpegPictureDOCX(t, noiseJPEG(t, 256, 256))
	convert := func(l models.Limits, hold int64) ([]byte, error) {
		var out bytes.Buffer
		_, err := FromDOCX(bytes.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(l), withSpool(hold), WithConvertTempDir(t.TempDir())).WriteTo(context.Background(), &out)
		return out.Bytes(), err
	}
	want, err := convert(models.Limits{}, -1)
	if err != nil {
		t.Fatal(err)
	}
	const parsedCap = 16 << 10
	if len(src) < 4*parsedCap {
		t.Fatalf("the source is %d bytes, too small to tell its photograph from its XML", len(src))
	}
	for _, hold := range []int64{-1, 1} {
		got, err := convert(models.Limits{MaxConvertInputBytes: parsedCap}, hold)
		if err != nil {
			t.Errorf("hold %d, cap %d below the file's %d bytes: %v, want the document", hold, parsedCap, len(src), err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("hold %d: the bytes differ from the default cap's", hold)
		}
		if _, err := convert(models.Limits{MaxConvertInputBytes: 64}, hold); !errors.Is(err, ErrConvertInputTooLarge) {
			t.Errorf("hold %d, cap below the XML: %v, want ErrConvertInputTooLarge", hold, err)
		}
	}
}

// TestConvert_PackageFileCapHolds pins that the package file itself stays
// bounded: one past both [models.Limits.MaxConvertInputBytes] and
// [models.Limits.MaxConvertOutputBytes] fails with
// [ErrConvertInputTooLarge], whether it would lie in memory or in a temp
// file.
func TestConvert_PackageFileCapHolds(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	src := jpegPictureDOCX(t, noiseJPEG(t, 64, 64))
	for _, hold := range []int64{-1, 1} {
		l := models.Limits{MaxConvertInputBytes: int64(len(src) - 2), MaxConvertOutputBytes: int64(len(src) - 1)}
		_, err := FromDOCX(bytes.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(l), withSpool(hold), WithConvertTempDir(t.TempDir())).WriteTo(context.Background(), io.Discard)
		if !errors.Is(err, ErrConvertInputTooLarge) {
			t.Errorf("hold %d: %v, want ErrConvertInputTooLarge", hold, err)
		}
	}
}
