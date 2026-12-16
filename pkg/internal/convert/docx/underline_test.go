package docx

import (
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// filledPaths returns the filled paths of frags and the groups inside
// them, in paint order.
func filledPaths(frags []typeset.Fragment) []*typeset.Path {
	var out []*typeset.Path
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			if v.Fill != nil {
				out = append(out, v)
			}
		case *typeset.Group:
			out = append(out, filledPaths(v.Content)...)
		}
	}
	return out
}

// TestWrapper_DrawsNoDecoration locks that a hyperlink and a comment's
// range draw no decoration of their own: an underlined run inside one is
// underlined once, and a run without an underline beside it none.
//
// # Corpus evidence
//
//   - litho/docx: hyperlinks, openxmlsdk/docx: hyperlink/hyperlink.docx,
//     poi/docx: document/delins.docx, 57312.docx: litho filled each
//     hyperlink's underline twice, the link element repeating its first
//     run's; Word prints one rectangle.
func TestWrapper_DrawsNoDecoration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"hyperlink", `<w:p><w:bookmarkStart w:id="1" w:name="h"/><w:bookmarkEnd w:id="1"/><w:hyperlink w:anchor="h"><w:r><w:rPr><w:u w:val="single"/></w:rPr><w:t>Link</w:t></w:r></w:hyperlink></w:p>`, 1},
		{"hyperlink, second run plain", `<w:p><w:bookmarkStart w:id="1" w:name="h"/><w:bookmarkEnd w:id="1"/><w:hyperlink w:anchor="h"><w:r><w:rPr><w:u w:val="single"/></w:rPr><w:t xml:space="preserve">Link </w:t></w:r><w:r><w:t>plain</w:t></w:r></w:hyperlink></w:p>`, 1},
		{"plain hyperlink", `<w:p><w:bookmarkStart w:id="1" w:name="h"/><w:bookmarkEnd w:id="1"/><w:hyperlink w:anchor="h"><w:r><w:t>Link</w:t></w:r></w:hyperlink></w:p>`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := convertBytes(t, docx(t, tc.body, nil), office.Options{})
			if got := len(filledPaths(doc.Pages[0].Content)); got != tc.want {
				t.Errorf("%d filled paths, want %d", got, tc.want)
			}
		})
	}
}

// TestUnderline_WordMetrics locks that Word's underline of a face it was
// measured on lies at the face's post metrics rounded to a quarter point,
// whatever face draws the glyphs: Calibri 11 1.25 points below the
// baseline, 0.75 thick, for single and dotted lines; a thick one keeps
// its own geometry, and a face without an entry its face's metrics.
func TestUnderline_WordMetrics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rpr  string
		top, thick float64
		measured   bool
	}{
		{"single", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="single"/>`, 1.25, 0.75, true},
		{"dotted", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="dotted"/>`, 1.25, 0.75, true},
		{"bold Times New Roman 12", `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:b/><w:sz w:val="24"/><w:u w:val="single"/>`, 1.25, 1.25, true},
		{"thick", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="thick"/>`, 0, 1.1, false},
		{"unmeasured face", `<w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans"/><w:sz w:val="22"/><w:u w:val="single"/>`, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `<w:p><w:r><w:rPr>` + tc.rpr + `</w:rPr><w:t>Underlined</w:t></w:r></w:p>`
			doc := convertBytes(t, docx(t, body, nil), office.Options{})
			var base float64
			var walk func([]typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						base = v.Origin.Y
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(doc.Pages[0].Content)
			paths := filledPaths(doc.Pages[0].Content)
			var strokes []*typeset.Path
			var collect func([]typeset.Fragment)
			collect = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Path:
						if v.Stroke != nil {
							strokes = append(strokes, v)
						}
					case *typeset.Group:
						collect(v.Content)
					}
				}
			}
			collect(doc.Pages[0].Content)
			var top, thick float64
			switch {
			case len(paths) == 1:
				lo, hi := math.Inf(1), math.Inf(-1)
				for _, op := range paths[0].Ops {
					if op.Kind == typeset.ClosePath {
						continue
					}
					lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
				}
				top, thick = lo-base, hi-lo
			case len(strokes) == 1:
				top, thick = strokes[0].Ops[0].P[0].Y-base-strokes[0].Stroke.Width/2, strokes[0].Stroke.Width
			default:
				t.Fatalf("%d filled paths and %d strokes, want one line", len(paths), len(strokes))
			}
			if tc.measured && (math.Abs(top-tc.top) > 1e-6 || math.Abs(thick-tc.thick) > 1e-6) {
				t.Errorf("underline %.3f below the baseline, %.3f thick; want %.2f and %.2f", top, thick, tc.top, tc.thick)
			}
			if !tc.measured && tc.thick > 0 && math.Abs(thick-tc.thick) > 1e-6 {
				t.Errorf("thick underline %.3f thick, want %.2f", thick, tc.thick)
			}
			if !tc.measured && math.Abs(top-1.25) < 1e-6 && math.Abs(thick-0.75) < 1e-6 {
				t.Errorf("underline at Calibri's single metrics, want its own")
			}
		})
	}
}

// TestStrike_WordMetrics locks that Word's strikeout of a face it was
// measured on lies at the face's OS/2 strikeout position and size rounded
// to a quarter point, apart from the run's underline: Calibri 11 2.75
// points above the baseline, 0.75 thick; a double strike's lines just
// above and just below that place.
func TestStrike_WordMetrics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rpr string
		// tops are the lines' tops above the baseline.
		tops  []float64
		thick float64
	}{
		{"single", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:strike/>`, []float64{2.75}, 0.75},
		{"bold Calibri 28", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:b/><w:sz w:val="56"/><w:strike/>`, []float64{7.0}, 2.5},
		{"double", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:dstrike/>`, []float64{3.5, 2.0}, 0.75},
		{"Times New Roman 16", `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="32"/><w:strike/>`, []float64{4.25}, 0.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `<w:p><w:r><w:rPr>` + tc.rpr + `</w:rPr><w:t>Struck</w:t></w:r></w:p>`
			doc := convertBytes(t, docx(t, body, nil), office.Options{})
			var base float64
			var walk func([]typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						base = v.Origin.Y
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(doc.Pages[0].Content)
			paths := filledPaths(doc.Pages[0].Content)
			if len(paths) != len(tc.tops) {
				t.Fatalf("%d filled paths, want %d", len(paths), len(tc.tops))
			}
			var tops []float64
			for _, p := range paths {
				lo, hi := math.Inf(1), math.Inf(-1)
				for _, op := range p.Ops {
					if op.Kind == typeset.ClosePath {
						continue
					}
					lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
				}
				if math.Abs(hi-lo-tc.thick) > 1e-6 {
					t.Errorf("line %.3f thick, want %.2f", hi-lo, tc.thick)
				}
				tops = append(tops, base-lo)
			}
			slices.Sort(tops)
			want := slices.Clone(tc.tops)
			slices.Sort(want)
			for i := range want {
				if math.Abs(tops[i]-want[i]) > 1e-6 {
					t.Errorf("line tops %v above the baseline, want %v", tops, want)
					break
				}
			}
		})
	}
}

// TestUnderline_WordPatterns locks that Word's dotted and dashed
// underlines draw in Word's patterns, in points whatever the size, heavy
// or not.
func TestUnderline_WordPatterns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rpr string
		want      []float64
	}{
		{"dotted Calibri 11", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="dotted"/>`, []float64{1.5, 1.5}},
		{"dottedHeavy Calibri 28", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="56"/><w:u w:val="dottedHeavy"/>`, []float64{1.5, 1.5}},
		{"dash Arial 8", `<w:rFonts w:ascii="Arial" w:hAnsi="Arial"/><w:sz w:val="16"/><w:u w:val="dash"/>`, []float64{4, 2}},
		{"dashLong Calibri 11", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="dashLong"/>`, []float64{8, 4}},
		{"dashDotHeavy Calibri 11", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="dashDotHeavy"/>`, []float64{3, 1, 1, 1}},
		{"dotDotDash Calibri 11", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/><w:u w:val="dotDotDash"/>`, []float64{2.25, 0.75, 0.75, 0.75, 0.75, 0.75}},
		{"dashedHeavy Times New Roman 20", `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="40"/><w:u w:val="dashedHeavy"/>`, []float64{4, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `<w:p><w:r><w:rPr>` + tc.rpr + `</w:rPr><w:t>Underlined</w:t></w:r></w:p>`
			doc := convertBytes(t, docx(t, body, nil), office.Options{})
			var dashes [][]float64
			var collect func([]typeset.Fragment)
			collect = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Path:
						if v.Stroke != nil {
							dashes = append(dashes, v.Stroke.Dash)
						}
					case *typeset.Group:
						collect(v.Content)
					}
				}
			}
			collect(doc.Pages[0].Content)
			if len(dashes) != 1 || !slices.EqualFunc(dashes[0], tc.want, func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }) {
				t.Errorf("dash arrays %v, want one of %v", dashes, tc.want)
			}
		})
	}
}

// TestUnderline_WordJoinsRuns locks how Word joins the underlines of runs
// that touch ([wordUnderlineLine]): a dash pattern runs on from the first
// run's start across the second, and a single underline under Calibri 11
// and 16 runs lies at the mean of their places and thicknesses counted by
// width, 1.5 points below the baseline, 1.0 thick, under both. A thick
// underline keeps each run's own, and so do runs of two faces.
func TestUnderline_WordJoinsRuns(t *testing.T) {
	t.Parallel()
	run := func(rpr, text string) string {
		return `<w:r><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/>` + rpr + `</w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r>`
	}
	strokes := func(frags []typeset.Fragment) []*typeset.Path {
		var out []*typeset.Path
		var collect func([]typeset.Fragment)
		collect = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Path:
					if v.Stroke != nil {
						out = append(out, v)
					}
				case *typeset.Group:
					collect(v.Content)
				}
			}
		}
		collect(frags)
		return out
	}
	t.Run("dash phase", func(t *testing.T) {
		t.Parallel()
		u := `<w:sz w:val="22"/><w:u w:val="dash"/>`
		doc := convertBytes(t, docx(t, `<w:p>`+run(u, "Lin")+run(u, "ed HHxx")+`</w:p>`, nil), office.Options{})
		s := strokes(doc.Pages[0].Content)
		if len(s) != 2 {
			t.Fatalf("%d strokes, want one a run", len(s))
		}
		x0, x1 := s[0].Ops[0].P[0].X, s[1].Ops[0].P[0].X
		if s[0].Stroke.DashPhase != 0 || x1 <= x0 || math.Abs(s[1].Stroke.DashPhase-math.Mod(x1-x0, 6)) > 1e-9 {
			t.Errorf("phases %v and %v at %v and %v, want 0 and the second run's distance from the first in the 6-point pattern", s[0].Stroke.DashPhase, s[1].Stroke.DashPhase, x0, x1)
		}
	})
	for _, tc := range []struct {
		name       string
		u          string
		top, thick [2]float64
	}{
		{"single under two sizes", `<w:u w:val="single"/>`, [2]float64{1.5, 1.5}, [2]float64{1, 1}},
		{"thick under two sizes", `<w:u w:val="thick"/>`, [2]float64{}, [2]float64{1.1, 1.6}},
		// Times New Roman 24: regular 1.25 thick, bold 2.25; no print shows
		// the two in one line.
		{"single under regular and bold", `<w:u w:val="single"/>`, [2]float64{}, [2]float64{1.25, 2.25}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first, second := run(`<w:sz w:val="22"/>`+tc.u, "Lined"), run(`<w:sz w:val="32"/>`+tc.u, " HHxx")
			if tc.thick[0] == 1.25 {
				tnr := func(rpr, text string) string {
					return `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/>` + rpr + `<w:sz w:val="48"/>` + tc.u + `</w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r>`
				}
				first, second = tnr("", "Lined"), tnr(`<w:b/>`, " HHxx")
			}
			body := `<w:p>` + first + second + `</w:p>`
			doc := convertBytes(t, docx(t, body, nil), office.Options{})
			var base float64
			var walk func([]typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						base = v.Origin.Y
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(doc.Pages[0].Content)
			paths := filledPaths(doc.Pages[0].Content)
			if len(paths) != 2 {
				t.Fatalf("%d filled paths, want one a run", len(paths))
			}
			for i, p := range paths {
				lo, hi := math.Inf(1), math.Inf(-1)
				for _, op := range p.Ops {
					if op.Kind != typeset.ClosePath {
						lo, hi = min(lo, op.P[0].Y), max(hi, op.P[0].Y)
					}
				}
				if math.Abs(hi-lo-tc.thick[i]) > 1e-6 || tc.top[i] > 0 && math.Abs(lo-base-tc.top[i]) > 1e-6 {
					t.Errorf("run %d: underline %.3f below the baseline, %.3f thick; want %.2f and %.2f", i, lo-base, hi-lo, tc.top[i], tc.thick[i])
				}
			}
		})
	}
}
