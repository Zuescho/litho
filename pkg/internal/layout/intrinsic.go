package layout

import (
	"github.com/gotenberg/litho/pkg/internal/css"
)

// edgesOf returns the padding, border widths and margins of b against the
// containing block width cbw, an auto margin as 0, without setting them.
func edgesOf(b *box, cbw float64) (pd, bd, m [4]float64) {
	st := b.st
	for s := range 4 {
		pd[s] = max(resolve(st.Padding[s], cbw), 0)
		if bs := st.Border[s].Style; bs != css.BorderNone && bs != css.BorderHidden {
			bd[s] = max(clamp(st.Border[s].Width), 0)
		}
		m[s] = resolve(st.Margin[s], cbw)
	}
	return pd, bd, m
}

// intrinsic returns the min- and max-content widths of b's content box
// (CSS Sizing 3, 5.1), memoized: a percentage width counts as auto, a
// fixed one as itself, a sizing keyword as [keywordIntrinsic] says, and
// min-width and max-width apply.
func (e *engine) intrinsic(b *box) (float64, float64) {
	if b.measured {
		return b.minW, b.maxW
	}
	b.measured = true
	src := b.sizeSrc()
	var lo, hi, clo, chi float64
	pd, bd, _ := edgesOf(b, 0)
	edges := pd[css.Left] + pd[css.Right] + bd[css.Left] + bd[css.Right]
	if b.kind == kindReplaced {
		w := 0.0
		if src.Width.Kind == css.Points {
			w = max(clamp(src.Width.Value), 0)
			if src.BoxSizing == css.BorderBox {
				w = max(w-edges, 0)
			}
		} else if b.picture != nil {
			// The box carries b's padding and borders, which a
			// border-box min or max size takes out (CSS UI 3, 4.1).
			w, _ = e.replacedSize(&box{st: autoWidth(src), picture: b.picture, kind: kindReplaced, pd: pd, bd: bd}, cblock{})
		}
		lo, hi = w, w
	} else {
		lo, hi = formatterFor(b).intrinsic(e, b)
		lo, hi = containedWidths(b, src, lo, hi)
		lo, hi = ratioIntrinsic(b, src, pd, bd, lo, hi)
		clo, chi = lo, hi
		if src.Width.Kind == css.Points {
			w := max(clamp(src.Width.Value), 0)
			if src.BoxSizing == css.BorderBox {
				w = max(w-edges, 0)
			}
			lo, hi = w, w
		}
		lo, hi = keywordWidth(src, lo, hi, clo, chi, edges)
		if src.Width.SizeCalc() {
			// A calc-size() width contributes its calculation of the
			// contribution its basis makes (CSS Sizing 4, 7.1).
			borderBox := src.BoxSizing == css.BorderBox
			lo, hi = throughCalc(src.Width, lo, edges, borderBox, 0), throughCalc(src.Width, hi, edges, borderBox, 0)
		}
	}
	if src.MaxWidth.Kind == css.Points {
		mx := clamp(src.MaxWidth.Value)
		if src.BoxSizing == css.BorderBox {
			mx -= edges
		}
		lo, hi = min(lo, max(mx, 0)), min(hi, max(mx, 0))
	}
	if k := src.MinWidth.Kind; k == css.Points || k == css.Calc {
		// A percentage of a min-width resolves against zero here (CSS
		// Sizing 3, 5.2.1c), and so does that of a calculation.
		mn := clamp(src.MinWidth.Resolve(0))
		if src.BoxSizing == css.BorderBox {
			mn -= edges
		}
		lo, hi = max(lo, mn), max(hi, mn)
	}
	if hasSizing(src) && b.kind != kindReplaced {
		lo, hi = keywordIntrinsic(src, lo, hi, clo, chi, edges)
	}
	hi = max(hi, lo)
	b.minW, b.maxW = lo, hi
	return lo, hi
}

// autoWidth returns a copy of st whose width is auto, for measuring a
// replaced box whose percentage width has no reference yet.
func autoWidth(st *css.Style) *css.Style {
	c := *st
	c.Width = css.Dimension{Kind: css.Auto}
	return &c
}

// contribution returns the min- and max-content contributions of b to its
// containing block: its margin box at its intrinsic widths (CSS Sizing 3,
// 5.2), auto margins counting as 0 and percentages resolving against 0.
func (e *engine) contribution(b *box) (float64, float64) {
	if b.kind == kindText || b.kind == kindBreak || b.kind == kindInline || b.abs || isLeader(b) {
		// A leader takes the room a line leaves: it contributes nothing
		// of its own (CSS Generated Content 3, leader()).
		// An absolutely positioned box is out of flow: it contributes
		// nothing (CSS Sizing 3, 5.2).
		return 0, 0
	}
	lo, hi := e.intrinsic(b)
	pd, bd, m := edgesOf(b, 0)
	out := pd[css.Left] + pd[css.Right] + bd[css.Left] + bd[css.Right]
	for _, s := range []css.Side{css.Left, css.Right} {
		if b.st.Margin[s].IsLength() && !wrapDistances(b) {
			out += m[s]
		}
	}
	return lo + out, hi + out
}

// wrapDistances reports a floating table laid out by Word's rules
// (css.Style.WordRules), whose horizontal margins are the distances the
// text keeps from it (ECMA-376 Part 1, 17.4.58 leftFromText and
// rightFromText): they keep the text away and take no part in the widths
// of the table or of the cell holding it.
//
// # Corpus evidence
//
//   - probe, docx: n01 and n02-docx-nested-tables F1, F2 (compatibility
//     modes 15 and 14): Word prints a floating table of rightFromText 720
//     in an autofit cell 139.2 pt wide at the cell's text width, its grid
//     139.2 or 250 pt, and the cell 150 pt as its grid says.
//   - libreoffice/docx ooxmlexport/fdo74357.docx: the outer table's right
//     border 8.65 pt right of Word's by the inner table's rightFromText.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/BingoSheet_TP10220238.dotx:
//     9.0 pt right of Word's by rightFromText.
func wrapDistances(b *box) bool {
	return b.tpart == partWrapper && b.float != css.FloatNone && b.st.WordRules > 0
}
