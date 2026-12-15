package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_OutputBound pins [models.Limits.MaxConvertOutputBytes]
// through the public API, for a document of each converter: under a bound
// of its file's size the document converts to the same bytes; one byte
// less, and the conversion fails with [ErrConvertOutputTooLarge], which
// wraps [ErrConvertInputTooLarge], returns no report, leaves the
// destination holding less than the bound and no PDF, and leaves no file
// in its temp directory; under a bound its pictures, page contents or
// fonts pass, it fails before the destination receives a byte.
func TestConvert_OutputBound(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	noise := noisePNG(t, 256, 256)
	pictures := fstest.MapFS{"noise.png": {Data: noise}}
	var cells strings.Builder
	for i := range 400 {
		fmt.Fprintf(&cells, "%d,w%d,%d\n", i, i, i*7)
	}
	for name, tc := range map[string]struct {
		format testFormat
		src    []byte
		// what names what the early refusal was writing.
		what string
	}{
		"text":     {format: formatText, src: []byte(strings.Repeat("words and more words on a line of text\n", 400)), what: "the output streams"},
		"html":     {format: formatHTML, src: []byte(`<p>A picture of noise.</p><img src="noise.png">`), what: "encoded pictures"},
		"markdown": {format: formatMarkdown, src: []byte("# Noise\n\n![noise](noise.png)\n"), what: "encoded pictures"},
		"docx":     {format: formatDOCX, src: longDOCX(t, 60), what: "the output streams"},
		"odt":      {format: formatODT, src: targetODT(t), what: "the output streams"},
		"xlsx":     {format: formatXLSX, src: longXLSX(t, 200), what: "the output streams"},
		"ods":      {format: formatODS, src: []byte(outputODS(40)), what: "the output streams"},
		"csv":      {format: formatCSV, src: []byte(cells.String()), what: "the output streams"},
		"pptx":     {format: formatPPTX, src: slidesPPTX(t, 12), what: "the output streams"},
		"odp":      {format: formatODP, src: []byte(outputODP(12)), what: "the output streams"},
		"image":    {src: noise, what: "encoded pictures"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			conversion := func(bound int64) *Conversion {
				opts := []ConvertOption{WithConvertFontDirs(dir), WithConvertTempDir(tmp), WithConvertLimits(models.Limits{MaxConvertOutputBytes: bound})}
				switch tc.format {
				case "":
					return FromImage(bytes.NewReader(tc.src), optionsAs[ImageOption](opts)...)
				case formatHTML:
					return FromHTML(bytes.NewReader(tc.src), append(optionsAs[HTMLOption](opts), WithResources(pictures))...)
				case formatMarkdown:
					return FromMarkdown(bytes.NewReader(tc.src), append(optionsAs[MarkdownOption](opts), WithResources(pictures))...)
				}
				return fromFormat(tc.format, bytes.NewReader(tc.src), opts...)
			}
			var whole bytes.Buffer
			if _, err := conversion(0).WriteTo(context.Background(), &whole); err != nil {
				t.Fatalf("under the default bound: %v", err)
			}
			size := int64(whole.Len())
			var at bytes.Buffer
			if _, err := conversion(size).WriteTo(context.Background(), &at); err != nil || !bytes.Equal(at.Bytes(), whole.Bytes()) {
				t.Fatalf("under a bound of its %d bytes: %v, %d bytes, want the same file", size, err, at.Len())
			}
			for _, tc := range []struct {
				bound int64
				// written is the most the destination may receive.
				written int64
				what    string
			}{
				{bound: size - 1, written: size - 1, what: "the file"},
				{bound: 1 << 10, written: 0, what: tc.what},
			} {
				var out bytes.Buffer
				rep, err := conversion(tc.bound).WriteTo(context.Background(), &out)
				if !errors.Is(err, ErrConvertOutputTooLarge) || !errors.Is(err, ErrConvertInputTooLarge) || !IsInvalidInput(err) || rep != nil {
					t.Fatalf("under %d bytes: %v, %+v, want ErrConvertOutputTooLarge wrapping ErrConvertInputTooLarge", tc.bound, err, rep)
				}
				if !strings.Contains(err.Error(), tc.what) || strings.Count(err.Error(), ErrConvertOutputTooLarge.Error()) != 1 {
					t.Errorf("under %d bytes: %q, want it to name %s, and the refusal once", tc.bound, err, tc.what)
				}
				if int64(out.Len()) > tc.written || bytes.HasSuffix(out.Bytes(), []byte("%%EOF\n")) {
					t.Errorf("under %d bytes: the destination holds %d bytes, want at most %d and no whole file", tc.bound, out.Len(), tc.written)
				}
				entries, err := os.ReadDir(tmp)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 0 {
					t.Errorf("under %d bytes: %d files left in the temp directory", tc.bound, len(entries))
				}
			}
		})
	}
}

// TestConvert_OutputBoundInAPipeline pins the bound on a conversion a
// [Pipeline] opens: the stage fails with [ErrConvertOutputTooLarge] and
// the pipeline removes the intermediate file the conversion wrote into.
func TestConvert_OutputBoundInAPipeline(t *testing.T) {
	t.Parallel()
	dir, tmp := convertFontDir(t), t.TempDir()
	src := strings.Repeat("words and more words on a line of text\n", 400)
	var whole bytes.Buffer
	if _, err := FromText(strings.NewReader(src), WithConvertFontDirs(dir)).WriteTo(context.Background(), &whole); err != nil {
		t.Fatal(err)
	}
	c := FromText(strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertOutputBytes: int64(whole.Len()) - 1}))
	var out bytes.Buffer
	if _, err := NewPipeline().Convert(c).WriteTo(context.Background(), &out, WithPipelineTempDir(tmp)); !errors.Is(err, ErrConvertOutputTooLarge) {
		t.Fatalf("pipeline: %v, want ErrConvertOutputTooLarge", err)
	}
	if out.Len() != 0 {
		t.Errorf("the pipeline wrote %d bytes, want none", out.Len())
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%d files left in the pipeline's temp directory", len(entries))
	}
}

// noisePNG returns a w by h PNG of random opaque pixels from a fixed seed,
// which Flate does not compress.
func noisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // test pixels, not a secret
	for i := range img.Pix {
		img.Pix[i] = byte(r.Uint32())
		if i%4 == 3 {
			img.Pix[i] = 0xff
		}
	}
	return encodePNG(t, img)
}

// outputODS returns a flat ODS of one sheet of n rows of two cells.
func outputODS(n int) string {
	var rows strings.Builder
	for i := range n {
		fmt.Fprintf(&rows, `<table:table-row><table:table-cell office:value-type="string"><text:p>Row</text:p></table:table-cell>`+
			`<table:table-cell office:value-type="float" office:value="%d"><text:p>%d</text:p></table:table-cell></table:table-row>`, i, i)
	}
	return `<?xml version="1.0" encoding="UTF-8"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" ` +
		`office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet"><office:body><office:spreadsheet>` +
		`<table:table table:name="S">` + rows.String() + `</table:table></office:spreadsheet></office:body></office:document>`
}

// outputODP returns a flat ODP of n slides, each holding one text box.
func outputODP(n int) string {
	var pages strings.Builder
	for i := range n {
		fmt.Fprintf(&pages, `<draw:page draw:name="p%d"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="3cm">`+
			`<draw:text-box><text:p>Roadmap %d</text:p></draw:text-box></draw:frame></draw:page>`, i+1, i+1)
	}
	return `<?xml version="1.0" encoding="UTF-8"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" ` +
		`xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" ` +
		`xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" ` +
		`office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.presentation"><office:body><office:presentation>` +
		pages.String() + `</office:presentation></office:body></office:document>`
}

// TestConvert_WriteErrorNamesTheWriteOnce pins that a destination that
// refuses the file fails the conversion with an error that names the write
// once, beside the destination's own error.
func TestConvert_WriteErrorNamesTheWriteOnce(t *testing.T) {
	t.Parallel()
	_, err := FromText(strings.NewReader("one line\n"), WithConvertFontDirs(convertFontDir(t))).WriteTo(context.Background(), fullDisk{})
	if err == nil {
		t.Fatal("converted to a destination that refuses every write")
	}
	if msg := err.Error(); strings.Count(msg, "writing the PDF") != 1 || strings.Contains(msg, "writing PDF") || !strings.Contains(msg, "no space left on device") {
		t.Errorf("error %q, want the write named once beside the destination's error", msg)
	}
}

// fullDisk is a destination that refuses every write, as a full disk does.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }
