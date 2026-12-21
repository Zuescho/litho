package pdf

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// budgetPeak converts with c's options and a Debug logger and returns the
// peak of the memory account the conversion logs, and its page count.
func budgetPeak(t *testing.T, c func(logger *slog.Logger) *Conversion) (int64, int) {
	t.Helper()
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rep, err := c(logger).WriteTo(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`convert: memory account" peak=(\d+)`).FindStringSubmatch(log.String())
	if m == nil {
		t.Fatalf("no memory account in the log:\n%s", log.String())
	}
	peak, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return peak, rep.Pages
}

// TestConvert_BudgetFiguresHold pins the costs the documentation of
// [models.Limits.MaxConvertMemoryBytes] states for documents of plain
// paragraphs: a text source about 3 bytes a source byte, under a page
// selection too, HTML about 120 bytes a source byte and some 250 KiB a
// full page, a DOCX some 220 KiB a full page, a sheet about 0.85 to 1.5
// KiB a cell. Each figure is held within a band around it: a change that moves
// one out of its band changes what the documentation promises, and the
// documentation with it.
func TestConvert_BudgetFiguresHold(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector, and its five conversions take half a minute under it")
	}
	t.Parallel()
	dir := convertFontDir(t)
	sentence := "The quick brown fox jumps over the lazy dog while the committee discusses the annual budget in great detail. "
	within := func(name string, got, lo, hi float64) {
		t.Helper()
		if got < lo || got > hi {
			t.Errorf("%s: %.1f, want within [%g, %g]", name, got, lo, hi)
		}
	}

	var text strings.Builder
	for text.Len() < 1<<20 {
		text.WriteString(sentence)
		if text.Len()%600 < len(sentence) {
			text.WriteString("\n")
		}
	}
	src := text.String()
	peak, _ := budgetPeak(t, func(l *slog.Logger) *Conversion {
		return FromText(strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLogger(l))
	})
	within("text, bytes a source byte", float64(peak)/float64(len(src)), 2, 6)
	peak, _ = budgetPeak(t, func(l *slog.Logger) *Conversion {
		return FromText(strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLogger(l), WithPageRanges("1"))
	})
	within("text under a page selection, bytes a source byte", float64(peak)/float64(len(src)), 2, 6)

	var html strings.Builder
	html.WriteString("<!DOCTYPE html><html><body>")
	for html.Len() < 256<<10 {
		html.WriteString("<p>" + strings.TrimSpace(sentence) + "</p>\n")
	}
	html.WriteString("</body></html>")
	page := html.String()
	peak, pages := budgetPeak(t, func(l *slog.Logger) *Conversion {
		return FromHTML(strings.NewReader(page), WithConvertFontDirs(dir), WithConvertLogger(l))
	})
	within("HTML, bytes a source byte", float64(peak)/float64(len(page)), 85, 160)
	within("HTML, KiB a page", float64(peak)/float64(pages)/1024, 170, 350)

	var body strings.Builder
	for range 1500 {
		body.WriteString(`<w:p><w:r><w:t>` + strings.TrimSpace(sentence) + `</w:t></w:r></w:p>`)
	}
	docx := docxOfBody(t, body.String())
	peak, pages = budgetPeak(t, func(l *slog.Logger) *Conversion {
		return FromDOCX(strings.NewReader(docx), WithConvertFontDirs(dir), WithConvertLogger(l))
	})
	within("DOCX, KiB a full page", float64(peak)/float64(pages)/1024, 150, 320)

	var csv strings.Builder
	const cells = 20000
	for i := range cells / 10 {
		for j := range 10 {
			if j > 0 {
				csv.WriteByte(',')
			}
			fmt.Fprintf(&csv, "%d", i*10+j)
		}
		csv.WriteByte('\n')
	}
	sheet := csv.String()
	peak, _ = budgetPeak(t, func(l *slog.Logger) *Conversion {
		return FromCSV(strings.NewReader(sheet), WithConvertFontDirs(dir), WithConvertLogger(l))
	})
	within("sheet, KiB a cell", float64(peak)/cells/1024, 0.8, 1.4)
}
