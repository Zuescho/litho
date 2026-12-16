package xlsx

import (
	"bytes"
	"context"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// overflowBox is a borderless text box whose ten lines of 11-point text
// overflow the 144 by 30 point box it is drawn at, its bodyPr attributes
// set to body.
func overflowBox(body string, lines int) string {
	var paras strings.Builder
	for range lines {
		paras.WriteString(`<a:p><a:r><a:rPr sz="1100"/><a:t>Line</a:t></a:r></a:p>`)
	}
	return `<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="T"/><xdr:cNvSpPr txBox="1"/></xdr:nvSpPr><xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="381000"/></a:xfrm>` +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/><a:ln><a:noFill/></a:ln></xdr:spPr>` +
		`<xdr:txBody><a:bodyPr ` + body + `/>` + paras.String() + `</xdr:txBody></xdr:sp>`
}

// textRuns returns the text runs of frags with whether a clip holds them.
func textRuns(frags []typeset.Fragment, clipped bool, out map[*typeset.Text]bool) {
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Text:
			out[f] = clipped
		case *typeset.Group:
			textRuns(f.Content, clipped || f.Clip != nil, out)
		}
	}
}

// TestRead_ShapeTextOverflow locks Excel's drawing of a shape's text that
// does not fit its box: drawn whole past the box, outside the shape's
// clip, and counted in the drawing's reach, unless bodyPr clips it;
// text that fits stays in the clip and sets no reach.
func TestRead_ShapeTextOverflow(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 144, Height: 30}
	for _, tc := range []struct {
		name, body string
		lines      int
		over       bool
	}{
		{name: "overflow", body: `wrap="square"`, lines: 10, over: true},
		{name: "clipped", body: `wrap="square" vertOverflow="clip"`, lines: 10},
		{name: "ellipsis", body: `wrap="square" vertOverflow="ellipsis"`, lines: 10},
		{name: "fits", body: `wrap="square"`, lines: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := readDrawing(t, overflowBox(tc.body, tc.lines))
			runs := map[*typeset.Text]bool{}
			textRuns(d.Picture.Vector(context.Background(), box), false, runs)
			if len(runs) != tc.lines {
				t.Fatalf("%d text runs, want %d", len(runs), tc.lines)
			}
			last := 0.0
			for r, clipped := range runs {
				if clipped == tc.over {
					t.Errorf("run at %v clipped %v, want %v", r.Origin, clipped, !tc.over)
				}
				last = max(last, r.Origin.Y)
			}
			var got typeset.Rect
			ok := false
			if d.Reach != nil {
				got, ok = reached(t.Context(), d, box)
			}
			switch {
			case tc.over && (!ok || got.Y+got.Height < last || got.Y > 0 || got.Width < box.Width):
				t.Errorf("reach %+v %v, want the box and every line, the last at %v", got, ok, last)
			case !tc.over && ok:
				t.Errorf("reach %+v, want none", got)
			}
		})
	}
}

// TestRead_ShapeTextOverflowReachesApart locks that an unfilled text box
// whose lines run past it, narrower than it, reaches its box and its
// lines as two boxes, not the box grown to the lines: Excel prints a page
// beside the lines, below the box, that neither reaches, only when
// something else does.
//
// # Corpus evidence
//
//   - probe, xlsx: x63a-painted-extent-bounds's textwide prints three
//     pages of the four its box grown to its lines would reach.
func TestRead_ShapeTextOverflowReachesApart(t *testing.T) {
	t.Parallel()
	d := readDrawing(t, overflowBox(`wrap="square"`, 10))
	box := typeset.Rect{Width: 144, Height: 30}
	parts := d.Reach(t.Context(), box)
	if len(parts) != 2 {
		t.Fatalf("reach %+v, want the box and the lines", parts)
	}
	if b := parts[0]; b != box {
		t.Errorf("first box %+v, want the text box %+v", b, box)
	}
	if l := parts[1]; l.Width >= box.Width/2 || l.Y+l.Height <= box.Height {
		t.Errorf("lines %+v, want narrower than half the box and past its bottom", l)
	}
}

// TestRead_ShapeTextOverflowReachHoldsNothing locks that measuring the
// lines of overflowing text for a drawing's reach leaves nothing charged
// past what the text's index holds ([textIndex]): the lines are dropped,
// and charged glyph runs would stay held until the document is written,
// one charge a measure.
func TestRead_ShapeTextOverflowReachHoldsNothing(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	drawing := `<xdr:wsDr ` + drawingNS + `><xdr:twoCellAnchor>` +
		`<xdr:from><xdr:col>1</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>11</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from>` +
		`<xdr:to><xdr:col>4</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>13</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to>` +
		overflowBox(`wrap="square"`, 10) + `<xdr:clientData/></xdr:twoCellAnchor></xdr:wsDr>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}}, minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": drawing})
	doc, _, err := load(ctx, bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := doc.Sheets[0].Drawings[0]
	if d.Reach == nil {
		t.Fatal("no reach")
	}
	box := typeset.Rect{Width: 144, Height: 30}
	if _, ok := reached(t.Context(), d, box); !ok {
		t.Fatal("no reach past the box")
	}
	before := mem.Held()
	if _, ok := reached(t.Context(), d, box); !ok {
		t.Fatal("no reach past the box")
	}
	if held := mem.Held(); held != before {
		t.Errorf("held %d bytes after a second reach, %d after the first", held, before)
	}
}

// TestRead_ShapeTextOverflowDrawnByPage locks that a drawing drawn for a page
// region lays out only the paragraphs of its text that reach the region
// ([sheet.Drawing.Draw]), each line where the whole drawing sets it.
func TestRead_ShapeTextOverflowDrawnByPage(t *testing.T) {
	t.Parallel()
	d := readDrawing(t, overflowBox(`wrap="square"`, 200))
	if d.Draw == nil {
		t.Fatal("no page drawing")
	}
	box := typeset.Rect{Width: 144, Height: 30}
	whole := map[*typeset.Text]bool{}
	textRuns(d.Picture.Vector(t.Context(), box), false, whole)
	area := typeset.Rect{X: -10, Y: 1000, Width: 200, Height: 300}
	part := map[*typeset.Text]bool{}
	textRuns(d.Draw(t.Context(), box, area), false, part)
	if len(whole) != 200 || len(part) == 0 || len(part) > 40 {
		t.Fatalf("%d runs for the region, %d for the drawing, want a few of 200", len(part), len(whole))
	}
	at := map[float64]*typeset.Text{}
	for r := range whole {
		at[r.Origin.Y] = r
	}
	for r := range part {
		if w := at[r.Origin.Y]; w == nil || !reflect.DeepEqual(*w, *r) {
			t.Errorf("run at %v differs from the drawing's", r.Origin)
		}
	}
	shown := 0
	for y := range at {
		if y >= area.Y && y <= area.Y+area.Height {
			shown++
		}
	}
	inside := 0
	for r := range part {
		if r.Origin.Y >= area.Y && r.Origin.Y <= area.Y+area.Height {
			inside++
		}
	}
	if inside != shown {
		t.Errorf("%d runs within the region, want the drawing's %d", inside, shown)
	}
	all := map[*typeset.Text]bool{}
	textRuns(d.Draw(t.Context(), box, typeset.Rect{X: math.Inf(-1), Y: math.Inf(-1), Width: math.Inf(1), Height: math.Inf(1)}), false, all)
	if len(all) != len(whole) {
		t.Errorf("%d runs for an unbounded region, want %d", len(all), len(whole))
	}
}

// TestRead_ShapeTextPastIndexKeepsToItsBox locks that text of more
// paragraphs than an index holds ([maxIndexedParagraphs]) keeps to its
// box: the drawing reaches nothing past it.
func TestRead_ShapeTextPastIndexKeepsToItsBox(t *testing.T) {
	t.Parallel()
	body := overflowBox(`wrap="square"`, 1)
	body = strings.Replace(body, `</xdr:txBody>`, strings.Repeat(`<a:p/>`, maxIndexedParagraphs)+`</xdr:txBody>`, 1)
	d := readDrawing(t, body)
	if d.Reach == nil {
		return
	}
	if got, ok := reached(t.Context(), d, typeset.Rect{Width: 144, Height: 30}); ok {
		t.Errorf("reach %+v, want none", got)
	}
}
