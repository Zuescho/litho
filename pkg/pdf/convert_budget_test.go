package pdf

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color/palette"
	"image/gif"
	"io"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_MemoryBudget pins [models.Limits.MaxConvertMemoryBytes] through
// the public API: a conversion the lowered budget cannot hold fails with
// [ErrConvertInputTooLarge], names what it was holding, and writes nothing;
// the same source converts under the default budget.
func TestConvert_MemoryBudget(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	// One source line is one paragraph, shaped whole: its shaping state is
	// held at once, whatever the pages it fills.
	text := strings.Repeat("words and more words on a line of text ", 1600)
	var cells strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&cells, "%d,w%d,%d,w%d\n", i, i, i*7, i*3)
	}
	// Paragraphs styled alike share one style: each of these has its own.
	var styled strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&styled, "<p style=\"margin-left: %dpx\">a paragraph of words</p>", i)
	}
	// A PNG or JPEG past the budget is read reduced: a GIF is not.
	var pic bytes.Buffer
	if err := gif.Encode(&pic, image.NewPaletted(image.Rect(0, 0, 1500, 1500), palette.Plan9), nil); err != nil {
		t.Fatal(err)
	}
	pictures := fstest.MapFS{"a.gif": {Data: pic.Bytes()}}
	docx := budgetDocx(t, 3000)
	for name, tc := range map[string]struct {
		format    testFormat
		src       string
		resources fstest.MapFS
		holds     string
		// limit is the lowered budget, 2 MiB when zero.
		limit int64
	}{
		"text shaping": {format: formatText, src: text, holds: "text being shaped"},
		// The document tree of the 2,000 paragraphs, about 2.4 MiB, is
		// charged before their styles: 4 MiB holds it and not the styles.
		"html styles":     {format: formatHTML, src: styled.String(), holds: "computed styles", limit: 4 << 20},
		"html tree":       {format: formatHTML, src: strings.Repeat("<p>a paragraph of words</p>", 4000), holds: "the document tree"},
		"markdown tree":   {format: formatMarkdown, src: strings.Repeat("- an item\n", 12000), holds: "the Markdown tree"},
		"csv cells":       {format: formatCSV, src: cells.String(), holds: "cells"},
		"docx paragraphs": {format: formatDOCX, src: docx, holds: "XML trees"},
		"html picture": {
			format: formatHTML, src: `<img src="a.gif">`, holds: "decoded pictures",
			resources: pictures,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conversion := func(opts ...ConvertOption) *Conversion {
				opts = append([]ConvertOption{WithConvertFontDirs(dir)}, opts...)
				if tc.resources != nil {
					return FromHTML(strings.NewReader(tc.src), append(optionsAs[HTMLOption](opts), WithResources(tc.resources))...)
				}
				return fromFormat(tc.format, strings.NewReader(tc.src), opts...)
			}
			limit := tc.limit
			if limit == 0 {
				limit = 2 << 20
			}
			var out bytes.Buffer
			rep, err := conversion(WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit})).WriteTo(context.Background(), &out)
			if !errors.Is(err, ErrConvertInputTooLarge) || rep != nil || !strings.Contains(err.Error(), tc.holds) {
				t.Fatalf("under %d bytes: %v, %+v, want ErrConvertInputTooLarge naming %s", limit, err, rep, tc.holds)
			}
			if out.Len() != 0 {
				t.Errorf("wrote %d bytes, want none", out.Len())
			}
			// The conversion under the default budget is a whole conversion,
			// seconds under the race detector, where the refusal stops at
			// the lowered budget: under the detector only the text runs it.
			if raceEnabled && name != "text shaping" {
				return
			}
			if _, err := conversion().WriteTo(context.Background(), &out); err != nil {
				t.Errorf("under the default budget: %v", err)
			}
		})
	}
}

// TestConvert_PagesLeaveTheBudgetOnceWritten pins the streaming of pages
// through the public API: a text whose pages together pass the budget
// converts under it, each page's glyphs given back once the page is
// written, with or without a page selection, which holds a page only
// until the pages it lists before it are written.
func TestConvert_PagesLeaveTheBudgetOnceWritten(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	// 4000 lines of 39 characters at 12 points fill 77 pages and hold about 7 MiB of
	// glyphs at once, and 2.8 MB of structure tree until the file is
	// written.
	text := strings.Repeat("words and more words on a line of text\n", 4000)
	low := []TextOption{WithConvertFontDirs(dir), WithFontSize(12), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 4 << 20})}
	var out bytes.Buffer
	rep, err := FromText(strings.NewReader(text), low...).WriteTo(context.Background(), &out)
	if err != nil || rep.Pages != 77 {
		t.Fatalf("under 4 MiB: %v, %+v, want 77 pages", err, rep)
	}
	rep, err = FromText(strings.NewReader(text), append(low, WithPageRanges("last,1"))...).WriteTo(context.Background(), &out)
	if err != nil || rep.Pages != 2 {
		t.Errorf("a selection of the last page and the first under 4 MiB: %v, %+v, want 2 pages", err, rep)
	}
}

// TestConvert_TextChargesThePieceItHolds pins that a plain text
// conversion charges what it holds of its source, the piece it reads at a
// time, not every byte it reads: the same lines with CR LF endings, a
// byte longer each, lay out alike and peak at the same charge.
func TestConvert_TextChargesThePieceItHolds(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	peak := func(src string) string {
		var log bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
		opts := []TextOption{WithConvertFontDirs(dir), WithConvertLogger(logger)}
		if _, err := FromText(strings.NewReader(src), opts...).WriteTo(context.Background(), io.Discard); err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`convert: memory account" peak=(\d+)`).FindStringSubmatch(log.String())
		if m == nil {
			t.Fatalf("no memory account in the log:\n%s", log.String())
		}
		return m[1]
	}
	line := "words and more words on a line of text"
	lf, crlf := peak(strings.Repeat(line+"\n", 4000)), peak(strings.Repeat(line+"\r\n", 4000))
	if lf != crlf {
		t.Errorf("peak %s bytes with LF endings, %s with CR LF, want the same", lf, crlf)
	}
}

// TestConvert_JustOverTheBudget pins the refusal of the smallest document
// a lowered [models.Limits.MaxConvertMemoryBytes] cannot hold, for the
// converters whose memory grows with what they keep until the file is
// written: the document one unit smaller converts, the smallest one past
// it fails with [ErrConvertInputTooLarge] from the memory budget, whose
// refusal names the memory it would pass the limit with.
func TestConvert_JustOverTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	for name, tc := range map[string]struct {
		format testFormat
		limit  int64
		src    func(n int) string
		max    int
	}{
		"text lines": {
			format: formatText, limit: 1 << 20, max: 1 << 12,
			src: func(n int) string { return strings.Repeat("words and more words on a line of text\n", n) },
		},
		"pptx slides": {
			format: formatPPTX, limit: 1 << 20, max: 1 << 10,
			src: func(n int) string { return string(slidesPPTX(t, n)) },
		},
		"odp slides": {
			format: formatODP, limit: 1 << 20, max: 1 << 11,
			src: func(n int) string { return budgetODP(n) },
		},
		"html paragraphs": {
			format: formatHTML, limit: 1 << 20, max: 1 << 12,
			src: func(n int) string { return strings.Repeat("<p>a paragraph of words</p>", n) },
		},
		"markdown items": {
			format: formatMarkdown, limit: 1 << 20, max: 1 << 12,
			src: func(n int) string { return strings.Repeat("- an item of words\n", n) },
		},
		// Each box paints 100 tiles of a gradient with a translucent stop:
		// the display list and the soft masks the writer keeps for them
		// are charged, not the boxes alone. Under 2 MiB: the writer's
		// compressor, 768 KiB, and one box's soft masks pass 1 MiB.
		"html tiled backgrounds": {
			format: formatHTML, limit: 2 << 20, max: 1 << 10,
			src: func(n int) string {
				return strings.Repeat(`<div style="width:50px;height:50px;background:linear-gradient(rgba(255,0,0,.5),transparent) 0 0/5px 5px"></div>`, n)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			convert := func(n int) error {
				opts := []ConvertOption{WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: tc.limit})}
				_, err := fromFormat(tc.format, strings.NewReader(tc.src(n)), opts...).WriteTo(context.Background(), io.Discard)
				return err
			}
			if err := convert(tc.max); !errors.Is(err, ErrConvertInputTooLarge) {
				t.Fatalf("%d units: %v, want ErrConvertInputTooLarge", tc.max, err)
			}
			// The smallest count refused: every smaller one converts.
			lo, hi := 1, tc.max
			for lo < hi {
				mid := (lo + hi) / 2
				if convert(mid) != nil {
					hi = mid
				} else {
					lo = mid + 1
				}
			}
			if lo == 1 {
				t.Fatal("a document of one unit is refused")
			}
			if err := convert(lo - 1); err != nil {
				t.Errorf("%d units: %v, want a conversion", lo-1, err)
			}
			err := convert(lo)
			t.Logf("refused from %d units: %v", lo, err)
			if !errors.Is(err, ErrConvertMemoryBudget) || !errors.Is(err, ErrConvertInputTooLarge) {
				t.Errorf("%d units: %v, want ErrConvertMemoryBudget wrapping ErrConvertInputTooLarge", lo, err)
			}
		})
	}
}

// budgetODP returns a flat ODP of n slides, each a title and a list of
// three items.
func budgetODP(n int) string {
	var body strings.Builder
	for i := range n {
		fmt.Fprintf(&body, `<draw:page draw:name="S%d" draw:master-page-name="Default">`+
			`<draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="3cm"><draw:text-box><text:p>Slide %d</text:p></draw:text-box></draw:frame>`+
			`<draw:frame svg:x="1cm" svg:y="5cm" svg:width="20cm" svg:height="10cm"><draw:text-box><text:list>`+
			`<text:list-item><text:p>First point</text:p></text:list-item><text:list-item><text:p>Second point</text:p></text:list-item>`+
			`<text:list-item><text:p>Third point</text:p></text:list-item></text:list></draw:text-box></draw:frame></draw:page>`, i, i)
	}
	return flatODF("presentation", pageLayout("PM1", "28cm", "21cm", ""),
		`<style:master-page style:name="Default" style:page-layout-name="PM1"/>`,
		`<office:presentation>`+body.String()+`</office:presentation>`)
}

// budgetDocx returns a WordprocessingML document of n short paragraphs.
func budgetDocx(t *testing.T, n int) string {
	t.Helper()
	var body strings.Builder
	for i := range n {
		fmt.Fprintf(&body, `<w:p><w:r><w:t>Paragraph %d of words</w:t></w:r></w:p>`, i)
	}
	return docxOfBody(t, body.String())
}

// docxOfBody returns a DOCX package whose body is body.
func docxOfBody(t *testing.T, body string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, part := range []struct{ name, data string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`},
	} {
		w, err := zw.Create(part.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(part.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestConvert_RefusedPeakWithinTwiceTheBudget holds the bound
// [models.Limits.MaxConvertMemoryBytes] states for a refused conversion:
// the heap it adds peaks within twice the budget, beside the source as it
// is read. A conversion holds what its budget accounts and the garbage
// the collector has not taken yet, which a collection every time the heap
// doubles keeps under the live heap. The documents hold what a few kilobytes
// can ask for: 64 MiB of text in 64 elements, which the XML tree charges
// as it reads it, and 40 bordered inline boxes cut on each of 4,000 lines,
// whose display list the painter charges as it paints it.
func TestConvert_RefusedPeakWithinTwiceTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 32 << 20
	r := rand.New(rand.NewPCG(1, 2))
	var long strings.Builder
	for range 64 {
		long.WriteString("<w:p><w:r><w:t>")
		for range 1 << 19 {
			if r.IntN(500) == 0 {
				long.WriteString("b ")
			} else {
				long.WriteString("a ")
			}
		}
		long.WriteString("</w:t></w:r></w:p>")
	}
	spans := "<p>" + strings.Repeat(`<span style="border:1px solid">`, 40) + strings.Repeat("word<br>", 4000) + strings.Repeat("</span>", 40) + "</p>"
	for name, tc := range map[string]struct {
		format testFormat
		src    string
	}{
		"docx of long texts":   {formatDOCX, docxOfBody(t, long.String())},
		"html of nested boxes": {formatHTML, spans},
	} {
		long.Reset()
		runtime.GC()
		sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		metrics.Read(sample)
		before := sample[0].Value.Uint64()
		var peak atomic.Uint64
		done := make(chan struct{})
		sampled := make(chan struct{})
		go func() {
			defer close(sampled)
			s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
			tick := time.NewTicker(time.Millisecond / 2)
			defer tick.Stop()
			for {
				select {
				case <-done:
					return
				case <-tick.C:
					metrics.Read(s)
					if v := s[0].Value.Uint64(); v > peak.Load() {
						peak.Store(v)
					}
				}
			}
		}()
		opts := []ConvertOption{WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: budget})}
		_, err := fromFormat(tc.format, strings.NewReader(tc.src), opts...).WriteTo(context.Background(), io.Discard)
		close(done)
		<-sampled
		if !errors.Is(err, ErrConvertInputTooLarge) {
			t.Fatalf("%s: %v, want ErrConvertInputTooLarge", name, err)
		}
		bound := uint64(2*budget + 3*len(tc.src) + 16<<20)
		grown := peak.Load() - min(before, peak.Load())
		t.Logf("%s: the heap grew %d MiB under a budget of %d MiB", name, grown>>20, budget>>20)
		if grown > bound {
			t.Errorf("%s: the heap grew %d MiB under a budget of %d MiB, past %d MiB", name, grown>>20, budget>>20, bound>>20)
		}
	}
}
