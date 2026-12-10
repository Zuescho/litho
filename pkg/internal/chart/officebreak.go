package chart

import (
	"strings"
	"unicode"

	"github.com/go-text/typesetting/segmenter"

	"github.com/gotenberg/litho/pkg/internal/text"
)

// officeSegments returns the pieces of s between the line break
// opportunities Office takes in chart text: those of UAX #14, less the one
// after a hyphen-minus or a solidus between two letters or digits, which
// Office keeps on one line ("YEAR-TO-DATE", "Banking/Brokerage"). Each piece
// keeps the spaces and the line break that end it.
//
// # Corpus evidence
//
//   - poi/xlsx: 45540_classic_Footer.xlsx, 45540_classic_Header.xlsx and
//     45544.xlsx, Excel: a 3-D pie's data label "Financial Services -
//     Investment Banking/Brokerage" breaks "Investment" / "Banking/Brokerage";
//     the labels "Finance (Analysis/ Treasury)" and "Investment
//     Management/ Research" break at the space after the solidus.
//   - openxmlsdk/xlsx: BusinessPerformancetest21_with_content_TP10209823.xltx
//     charts 14 and 15, Excel: the category labels "YEAR-TO-DATE" and
//     "QUARTER-TO-DATE" of 3-D bars print whole on one line, where UAX #14
//     breaks after each hyphen.
//   - openxmlsdk/xlsx: RelationalPivotA2.xlsx, Excel: data labels narrower
//     than their words break inside them, after hyphens among other places
//     ("QUICK-", "B-"), as a piece wider than the room does here.
//   - The Office references of the other charts whose text holds such a
//     hyphen or solidus print it whole on its line.
func officeSegments(s string) []string {
	r := []rune(s)
	var seg segmenter.Segmenter
	seg.Init(r)
	var out []string
	join := false
	for it := seg.LineIterator(); it.Next(); {
		l := it.Line()
		piece := string(l.Text)
		if join && len(out) > 0 {
			out[len(out)-1] += piece
		} else {
			out = append(out, piece)
		}
		end := l.Offset + len(l.Text)
		join = end >= 2 && end < len(r) && (r[end-1] == '-' || r[end-1] == '/') && wordRune(r[end-2]) && wordRune(r[end])
	}
	return out
}

// wordRune reports a letter or a digit.
func wordRune(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }

// officeJoins reports whether s holds a hyphen-minus or a solidus between
// two letters or digits, where Office's breaks differ from UAX #14's.
func officeJoins(s string) bool {
	r := []rune(s)
	for i := 1; i+1 < len(r); i++ {
		if (r[i] == '-' || r[i] == '/') && wordRune(r[i-1]) && wordRune(r[i+1]) {
			return true
		}
	}
	return false
}

// officeLines breaks s into the lines Office gives it in ts, no wider than
// maxW points where its pieces allow (officeSegments): it fills each line
// with the pieces that fit and joins the lines with line breaks for the
// text stack, which breaks a piece wider than maxW on its own.
func (rd *renderer) officeLines(s string, ts text.Style, maxW float64) string {
	width := func(line string) float64 {
		ls, _, err := rd.fonts.Layout(rd.ctx, []text.Run{{Text: line, Style: ts}}, 1e4, text.Options{Whitespace: text.Preserve})
		if err != nil || len(ls) == 0 {
			return 0
		}
		return ls[0].Width
	}
	var b strings.Builder
	cur := ""
	for _, p := range officeSegments(s) {
		if cur != "" && !strings.HasSuffix(cur, "\n") && width(cur+strings.TrimRight(p, "\n")) > maxW {
			b.WriteString(cur)
			b.WriteByte('\n')
			cur = ""
		}
		cur += p
		if strings.HasSuffix(cur, "\n") {
			b.WriteString(cur)
			cur = ""
		}
	}
	b.WriteString(cur)
	return b.String()
}
