package compliance

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// partsOf returns the parts the decoded streams data make, each with the
// newline [readPageContentBytes] writes after it.
func partsOf(data ...string) []*pagePart {
	parts := make([]*pagePart, len(data))
	for i, d := range data {
		parts[i] = &pagePart{data: []byte(d + "\n")}
	}
	return parts
}

// partsReadAlone reports whether parts read alone read to what their whole
// content reads to ([readAlone]).
func partsReadAlone(ctx context.Context, parts []*pagePart) bool {
	reads := make([]partContent, len(parts))
	for i, p := range parts {
		reads[i] = p.content(ctx)
	}
	return readAlone(ctx, parts, reads)
}

// assertComposedReadsWhole fails t when the parts data make read to other
// operations, integer overflows, format violations or failure than their
// whole content does.
func assertComposedReadsWhole(t *testing.T, data ...string) {
	t.Helper()
	ctx := context.Background()
	parts := partsOf(data...)
	got := composeParts(ctx, parts)
	ops, overflows, format, err := content.ParseStreamDataForCompliance(ctx, joinParts(parts))
	if !reflect.DeepEqual(got.ops, ops) {
		t.Errorf("%q: operations %v, the whole content reads %v", data, got.ops, ops)
	}
	if !reflect.DeepEqual(got.overflows, overflows) {
		t.Errorf("%q: overflows %v, the whole content reads %v", data, got.overflows, overflows)
	}
	if len(got.format) != len(format) {
		t.Errorf("%q: %d format violations, the whole content reads %d", data, len(got.format), len(format))
	} else {
		for i := range format {
			if got.format[i].Operator != format[i].Operator || got.format[i].Err.Error() != format[i].Err.Error() {
				t.Errorf("%q: format violation %d is %v on %q, the whole content reads %v on %q",
					data, i, got.format[i].Err, got.format[i].Operator, format[i].Err, format[i].Operator)
			}
		}
	}
	if (got.err == nil) != (err == nil) {
		t.Errorf("%q: error %v, the whole content reads %v", data, got.err, err)
	}
}

// TestComposeParts_ReadsAsTheWholeContent pins that a composed page reads to
// what its whole content reads to (see [composeParts]), and that its parts are
// read alone only where every cut falls between two operations: ISO 32000-1,
// 7.8.2 lets a page cut its content between any two tokens.
func TestComposeParts_ReadsAsTheWholeContent(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		parts []string
		alone bool
	}{
		{"cut between operations", []string{"0 0 m 10 10 l S", "1 0 0 RG 0 0 5 5 re f"}, true},
		{"three parts", []string{"q 0 0", "m 10 10 l S", "Q"}, false},
		{"three parts cut between operations", []string{"q", "0 0 m 10 10 l S", "Q"}, true},
		{"operands cut from their operator", []string{"q 1 0 0 1 5 5", "cm 0 0 m 1 1 l S Q"}, false},
		{"string cut", []string{"BT (abc", "def) Tj ET"}, false},
		{"array cut", []string{"[1 2", "] 0 d S"}, false},
		{"dictionary cut", []string{"/P <</MCID 0", ">> BDC EMC"}, false},
		{"inline image", []string{"BI /W 1 /H 1 /BPC 8 /CS /G ID \x00\nEI", "0 0 m S"}, false},
		{"inline image last", []string{"0 0 m S", "BI /W 1 /H 1 /BPC 8 /CS /G ID \x00\nEI"}, false},
		{"stray bracket ends the reading", []string{"0 0 m ] 1 1 l", "S"}, false},
		{"stray bracket last", []string{"0 0 m S", "1 1 l ] S"}, true},
		{"comment at the end", []string{"0 0 m S % note", "f"}, false},
		{"null at the end", []string{"0 0 m S \x00", "f"}, false},
		{"glued operators", []string{"BT ET ETBT", "Q"}, true},
		{"undefined operators", []string{"1 2 zz 0 0 m S", "3 yy"}, true},
		{"bad hex string", []string{"BT <4G> Tj ET", "BT <41 42> Tj ET"}, true},
		{"integer past 64 bits", []string{"99999999999999999999 w S", "1 w"}, true},
		{"empty part", []string{"", "0 0 m S"}, true},
		{"white space part", []string{"0 0 m S", "  \t "}, true},
		{"operands alone last", []string{"0 0 m S", "1 2 3"}, false},
		{"nesting across parts", []string{"q q q q q q q q q q q q q q q q", "q q q q q q q q q q q q q q q Q"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertComposedReadsWhole(t, tc.parts...)
			if got := partsReadAlone(context.Background(), partsOf(tc.parts...)); got != tc.alone {
				t.Errorf("parts read alone: %v, want %v", got, tc.alone)
			}
		})
	}
}

// FuzzComposeParts checks on any two streams that a composed page reads to
// what its whole content reads to ([composeParts]).
func FuzzComposeParts(f *testing.F) {
	f.Add([]byte("0 0 m 10 10 l S"), []byte("1 0 0 RG 0 0 5 5 re f"))
	f.Add([]byte("q 1 0 0 1 5 5"), []byte("cm Q"))
	f.Add([]byte("BT (abc"), []byte("def) Tj ET"))
	f.Fuzz(func(t *testing.T, a, b []byte) {
		if len(a)+len(b) > 1<<12 {
			return
		}
		assertComposedReadsWhole(t, string(a), string(b))
	})
}

// letterheadPDF builds a document of pages pages whose /Contents are direct
// arrays naming one stream every page shares, of letterhead, and a stream of
// the page's own, of own, the shared one at index at of the array, or, with
// whole set, a stream of each page's own holding the two read as one.
func letterheadPDF(pages int, letterhead, own string, at int, whole bool) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "", defaultStream("", letterhead)}
	var kids strings.Builder
	for i := range pages {
		page := len(objs) + 1
		fmt.Fprintf(&kids, "%d 0 R ", page)
		contents := fmt.Sprintf("%d 0 R", page+1)
		body := own
		switch {
		case whole && at == 0:
			body = letterhead + "\n" + own
		case whole:
			body = own + "\n" + letterhead
		case at == 0:
			contents = fmt.Sprintf("[3 0 R %d 0 R]", page+1)
		default:
			contents = fmt.Sprintf("[%d 0 R 3 0 R]", page+1)
		}
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents %s >>", contents),
			defaultStream("", strings.ReplaceAll(body, "PAGE", fmt.Sprint(i+1))))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	return cyclePDF(objs...)
}

// TestComposedPagesJudgedAsTheirWholeContent pins that pages whose arrays share
// a stream are judged as their whole contents are: each page's content, its
// shared stream and its own, fails every rule as often as the same content
// written as one stream of the page's own does (see [pagePart]), whether the
// shared stream comes first or last, and whether the cut between them falls
// between two operations or inside one, where the page's own stream takes its
// operands from the shared one. The q/Q nesting the shared stream opens is
// carried into the page's own.
func TestComposedPagesJudgedAsTheirWholeContent(t *testing.T) {
	t.Parallel()

	// The drawing after the probes holds the letterhead past
	// [MinSharedPartBytes], so the pages are read as parts.
	letterhead := "q q q q q q q q q q q q q q q q 1 2 zz BT <4G> Tj ET 99999999999999999999 w " +
		"0 0 m 50000 50000 l S /DeviceRGB cs 1 0 0 sc 0 0 5 5 re f " +
		strings.Repeat("0 0 m 10 10 l S ", MinSharedPartBytes/16)
	for _, tc := range []struct {
		name string
		own  string
		at   int
	}{
		{"shared first", "q q q q q q q q q q q q q q q yy PAGE 10 10 10 re f Q", 0},
		{"shared last", "q q q yy PAGE 10 10 10 re f Q", 1},
		{"cut inside an operation", "cm PAGE 10 10 10 re f Q", 0},
	} {
		for _, profile := range []string{string(models.PDFA1b), string(models.PDFA2b), string(models.PDFUA1)} {
			t.Run(tc.name+" "+profile, func(t *testing.T) {
				t.Parallel()
				lh := letterhead
				if tc.name == "cut inside an operation" {
					lh += " q 1 0 0 1 5 5"
				}
				_, composed := validateCounted(t, letterheadPDF(5, lh, tc.own, tc.at, false), profile)
				_, whole := validateCounted(t, letterheadPDF(5, lh, tc.own, tc.at, true), profile)
				if !reflect.DeepEqual(composed, whole) {
					t.Errorf("composed pages fail %v, their whole contents %v", composed, whole)
				}
				if len(whole) == 0 {
					t.Error("the whole contents fail nothing; the fixture tests nothing")
				}
			})
		}
	}
}

// liveHeapPeak returns the most live heap the runtime marked while run ran.
func liveHeapPeak(run func()) uint64 {
	runtime.GC()
	var peak atomic.Uint64
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		for {
			metrics.Read(sample)
			if v := sample[0].Value.Uint64(); v > peak.Load() {
				peak.Store(v)
			}
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	run()
	close(done)
	<-stopped
	return peak.Load()
}

// composedHeapCeiling bounds how much more live heap validating
// [letterheadPDF] holds than validating its pages without the letterhead: the
// letterhead and its operations once, the readings [pageReadings] keeps
// within [maxPageReadingBytes], and the ones the check groups read at once:
// 220 to 290 MiB at PDF/A-2b, of which the cache held 190 MiB, where each
// page keeping its whole content and its operations held about 800 MiB. How
// many readings the check groups hold at once follows their timing, and a
// loaded machine measured 327 MiB, so the ceiling leaves that room and stays
// far under what a page keeping its whole content holds.
const composedHeapCeiling = maxPageReadingBytes + 256<<20

// TestComposedPagesHoldTheSharedStreamOnce pins that a validation holds a
// stream every page's array shares once, whatever the number of pages (see
// [pagePart]): 200 pages sharing a letterhead of 240 KB hold at most
// [composedHeapCeiling] more live heap than the same pages without it, at
// PDF/A-2b and at PDF/UA-1.
//
// It is not parallel: the live heap is the whole process's.
func TestComposedPagesHoldTheSharedStreamOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("validates 200 pages twice a profile")
	}
	const pages = 200
	letterhead := strings.Repeat("10 20 m 30 40 l S\n", 240<<10/18)
	for _, profile := range []string{string(models.PDFA2b), string(models.PDFUA1)} {
		t.Run(profile, func(t *testing.T) {
			with := liveHeapPeak(func() {
				validateCounted(t, letterheadPDF(pages, letterhead, "0 0 1 rg PAGE 10 50 50 re f", 0, false), profile)
			})
			without := liveHeapPeak(func() { validateCounted(t, letterheadPDF(pages, "", "0 0 1 rg PAGE 10 50 50 re f", 0, false), profile) })
			if with > without+composedHeapCeiling {
				t.Errorf("validation held %d MiB of live heap with the letterhead, %d MiB without, ceiling %d MiB more",
					with>>20, without>>20, composedHeapCeiling>>20)
			}
		})
	}
}

// TestComposedParts_OnlyOverSharedBytesWorthIt pins that a page is read as
// parts only when the streams its array shares with other pages hold at least
// [MinSharedPartBytes] decoded bytes: two marker streams of a few bytes every
// page names, as content tagging writes, leave each page a plain array page,
// read whole by [readPageContentBytes], where parts would cost each reading a
// probe of the cut and a composition for nothing.
func TestComposedParts_OnlyOverSharedBytesWorthIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		letterhead string
		composed   bool
	}{
		{"a marker of a few bytes", "/Document <</MCID 0>> BDC", false},
		{"just under the threshold", "q " + strings.Repeat("0 0 m S ", (MinSharedPartBytes-8)/8) + "Q", false},
		{"a letterhead past the threshold", "q " + strings.Repeat("0 0 m 10 10 l S ", MinSharedPartBytes/16) + "Q", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := withSharedPageContents(context.Background())
			data := letterheadPDF(3, tc.letterhead, "0 0 1 rg 1 1 5 5 re f", 0, false)
			doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				t.Fatal(err)
			}
			cat, err := document.ResolveCatalog(ctx, doc)
			if err != nil {
				t.Fatal(err)
			}
			pages := collectPageObjects(ctx, doc, cat.Dict)
			shareContents(ctx, doc, pages)
			for i, p := range pages {
				_, composed, err := composedParts(ctx, doc, p.dict)
				if err != nil || composed != tc.composed {
					t.Errorf("page %d (letterhead of %d bytes): composed %v (%v), want %v", i+1, len(tc.letterhead), composed, err, tc.composed)
				}
			}
		})
	}
}
