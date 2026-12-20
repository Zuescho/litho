package pdf

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// sheetBook is the shape of a generated workbook: rows of cols cells,
// each the text text returns for it, styled by style when set, with merges
// of the cells it lists.
type sheetBook struct {
	rows, cols int
	text       func(r, c int) string
	// styles is the count of cell formats styles.xml declares; style
	// returns the one a cell takes.
	styles int
	style  func(r, c int) int
	merges []string
}

// xlsx returns the workbook as an XLSX package of one sheet, every cell an
// inline string.
func (s sheetBook) xlsx(t *testing.T) []byte {
	t.Helper()
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	const relNS = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
	var data strings.Builder
	for r := 1; r <= s.rows; r++ {
		fmt.Fprintf(&data, `<row r="%d">`, r)
		for c := range s.cols {
			st := ""
			if s.style != nil {
				st = fmt.Sprintf(` s="%d"`, s.style(r, c))
			}
			fmt.Fprintf(&data, `<c r="%s%d" t="inlineStr"%s><is><t>%s</t></is></c>`, columnLetters(c), r, st, s.text(r, c))
		}
		data.WriteString(`</row>`)
	}
	sheet := `<worksheet ` + ns + `><sheetData>` + data.String() + `</sheetData>`
	if len(s.merges) > 0 {
		sheet += fmt.Sprintf(`<mergeCells count="%d">`, len(s.merges))
		for _, m := range s.merges {
			sheet += `<mergeCell ref="` + m + `"/>`
		}
		sheet += `</mergeCells>`
	}
	sheet += `</worksheet>`
	types := `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`
	rels := `<Relationships ` + relNS + `><Relationship Id="rIdS1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>`
	files := [][2]string{
		{"_rels/.rels", `<Relationships ` + relNS + `><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook ` + ns + `><sheets><sheet name="S1" sheetId="1" r:id="rIdS1"/></sheets></workbook>`},
		{"xl/worksheets/sheet1.xml", sheet},
	}
	if s.styles > 0 {
		// Each format its own font colour and fill, so that no two
		// cells of different formats draw alike.
		var fonts, fills, xfs strings.Builder
		for i := range s.styles {
			fmt.Fprintf(&fonts, `<font><sz val="%d"/><color rgb="FF%06X"/><name val="Calibri"/></font>`, 9+i%5, uint32(i)*2654435761&0xFFFFFF)
			fmt.Fprintf(&fills, `<fill><patternFill patternType="solid"><fgColor rgb="FF%06X"/></patternFill></fill>`, (i*40503)&0xFFFFFF)
			fmt.Fprintf(&xfs, `<xf numFmtId="0" fontId="%d" fillId="%d" borderId="0" applyFont="1" applyFill="1"/>`, i, i+2)
		}
		files = append(files, [2]string{"xl/styles.xml", `<styleSheet ` + ns + `>` +
			fmt.Sprintf(`<fonts count="%d">%s</fonts>`, s.styles, fonts.String()) +
			fmt.Sprintf(`<fills count="%d"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>%s</fills>`, s.styles+2, fills.String()) +
			`<borders count="1"><border/></borders><cellStyleXfs count="1"><xf/></cellStyleXfs>` +
			fmt.Sprintf(`<cellXfs count="%d">%s</cellXfs>`, s.styles, xfs.String()) +
			`</styleSheet>`})
		types += `<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`
		rels += `<Relationship Id="rIdSt" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`
	}
	files = append(files, [2]string{"[Content_Types].xml", types + `</Types>`}, [2]string{"xl/_rels/workbook.xml.rels", rels + `</Relationships>`})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// columnLetters returns the letters of the 0-based column c.
func columnLetters(c int) string {
	s := ""
	for c++; c > 0; c = (c - 1) / 26 {
		s = string(rune('A'+(c-1)%26)) + s
	}
	return s
}

// heapAgainstAccount converts src and samples, every few milliseconds
// until it ends, the live heap after a collection beside the bytes the
// conversion's memory account holds then. It returns the largest excess of
// the heap over the account, negative while the account covers it, the
// sample it was taken at and the count of samples.
func heapAgainstAccount(t *testing.T, src []byte, opts ...ConvertOption) (excess int64, at string, samples int) {
	t.Helper()
	var (
		mu  sync.Mutex
		bud *limits.Budget
	)
	hook := convertOption(func(c *convertConfig) {
		c.budgetHook = func(b *limits.Budget) {
			mu.Lock()
			bud = b
			mu.Unlock()
		}
	})
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	base := int64(ms.HeapAlloc) //nolint:gosec // a heap size
	excess = -1 << 62
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(2 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			mu.Lock()
			b := bud
			mu.Unlock()
			if b == nil {
				continue
			}
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			live, held := int64(m.HeapAlloc)-base, b.Held() //nolint:gosec // a heap size
			samples++
			if live-held > excess {
				excess, at = live-held, fmt.Sprintf("live heap %d bytes, account %d bytes", live, held)
			}
		}
	}()
	_, err := fromFormat(formatXLSX, bytes.NewReader(src), append(opts, hook)...).WriteTo(context.Background(), io.Discard)
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	return excess, at, samples
}

// TestConvert_SheetHeapStaysUnderTheAccount checks that the memory account
// of a workbook's conversion covers its live heap at every moment sampled,
// whatever its cells hold: short values, long strings overflowing across
// pages, merged cells, many styles. A measurement, run by hand with
// LITHO_SHEET_HEAP set: it collects every two milliseconds, which takes a
// minute.
func TestConvert_SheetHeapStaysUnderTheAccount(t *testing.T) {
	if os.Getenv("LITHO_SHEET_HEAP") == "" {
		t.Skip("LITHO_SHEET_HEAP is not set")
	}
	if raceEnabled {
		t.Skip("measures the heap, which the race detector inflates")
	}
	dir := convertFontDir(t)
	for _, tc := range []struct {
		name string
		book sheetBook
	}{
		{"short values", sheetBook{rows: 4000, cols: 8, text: func(r, c int) string { return fmt.Sprintf("v%d", r*8+c) }}},
		{"long strings", sheetBook{rows: 1500, cols: 4, text: func(r, c int) string { return keptText(r*4+c, 1024) }}},
		{"merged cells", func() sheetBook {
			b := sheetBook{rows: 4000, cols: 8, text: func(r, c int) string { return fmt.Sprintf("m%d", r*8+c) }}
			for r := 1; r < 4000; r += 2 {
				for c := 0; c < 8; c += 2 {
					b.merges = append(b.merges, fmt.Sprintf("%s%d:%s%d", columnLetters(c), r, columnLetters(c+1), r+1))
				}
			}
			return b
		}()},
		{"many styles", sheetBook{rows: 4000, cols: 8, text: func(r, c int) string { return fmt.Sprintf("s%d", r*8+c) },
			styles: 8000, style: func(r, c int) int { return (r*8 + c) % 8000 }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			excess, at, n := heapAgainstAccount(t, tc.book.xlsx(t), WithConvertFontDirs(dir))
			t.Logf("%d samples; nearest: %s", n, at)
			if n == 0 {
				t.Fatal("no sample")
			}
			if excess > 0 {
				t.Errorf("the live heap passes the account by %d bytes: %s", excess, at)
			}
		})
	}
}
