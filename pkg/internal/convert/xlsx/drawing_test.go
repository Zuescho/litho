package xlsx

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pngBytes returns a 4 by 2 pixel PNG.
func pngBytes(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// drawingNS declares the namespaces of a drawing part.
const drawingNS = `xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" ` +
	`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
	`xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"`

// TestRead_Drawings checks the three anchors, a picture, a chart frame,
// shapes and a group drawn as one picture, a hidden shape left out, and
// what each says to a reader: a description, else a title, and the
// decorative flag; and the link a drawing carries, external or to a place
// in the workbook.
func TestRead_Drawings(t *testing.T) {
	t.Parallel()
	pic := `<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="Logo" descr="Company logo" title="Logo"><a:hlinkClick r:id="rIdLink"/></xdr:cNvPr><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rIdImg"/></xdr:blipFill>` +
		`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="127000" cy="63500"/></a:xfrm><a:prstGeom prst="rect"/></xdr:spPr></xdr:pic>`
	shape := func(name, geom, extra string) string {
		return `<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="3" name="` + name + `"` + extra + `/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm>` +
			`<a:prstGeom prst="` + geom + `"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></xdr:spPr></xdr:sp>`
	}
	drawing := `<xdr:wsDr ` + drawingNS + `>` +
		`<xdr:twoCellAnchor editAs="oneCell"><xdr:from><xdr:col>1</xdr:col><xdr:colOff>12700</xdr:colOff><xdr:row>2</xdr:row><xdr:rowOff>25400</xdr:rowOff></xdr:from>` +
		`<xdr:to><xdr:col>3</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>5</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to>` + pic + `<xdr:clientData/></xdr:twoCellAnchor>` +
		`<xdr:oneCellAnchor><xdr:from><xdr:col>0</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>0</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from><xdr:ext cx="254000" cy="127000"/>` +
		`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="4" name="Chart 1" title=" Sales "><a:hlinkClick r:id="rIdHere"/></xdr:cNvPr><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr><xdr:xfrm/>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart r:id="rIdChart"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:oneCellAnchor>` +
		`<xdr:absoluteAnchor><xdr:pos x="127000" y="254000"/><xdr:ext cx="127000" cy="127000"/>` + shape("Oval", "ellipse", "") + `<xdr:clientData/></xdr:absoluteAnchor>` +
		`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="127000" cy="127000"/>` + shape("Gone", "rect", ` hidden="1"`) + `<xdr:clientData/></xdr:absoluteAnchor>` +
		`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="254000" cy="127000"/><xdr:grpSp><xdr:nvGrpSpPr><xdr:cNvPr id="9" name="Group"><a:extLst><a:ext uri="{C183D7F6-B498-43B3-948B-1728B52AA6E4}"><adec:decorative xmlns:adec="http://schemas.microsoft.com/office/drawing/2017/decorative" val="1"/></a:ext></a:extLst></xdr:cNvPr><xdr:cNvGrpSpPr/></xdr:nvGrpSpPr>` +
		`<xdr:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="254000" cy="127000"/><a:chOff x="0" y="0"/><a:chExt cx="25400" cy="12700"/></a:xfrm></xdr:grpSpPr>` +
		shape("In", "star5", "") + `</xdr:grpSp><xdr:clientData/></xdr:absoluteAnchor>` +
		`</xdr:wsDr>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{
			"xl/drawings/drawing1.xml": drawing,
			"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rIdImg" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/>` +
				`<Relationship Id="rIdChart" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart" Target="../charts/chart1.xml"/>` +
				`<Relationship Id="rIdLink" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="file:///C:\TEMP\a.xlsx" TargetMode="External"/>` +
				`<Relationship Id="rIdHere" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="#S!A1"/></Relationships>`,
			"xl/media/image1.png":  pngBytes(t),
			"xl/charts/chart1.xml": `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"/>`,
		})
	doc, warnings := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 4 {
		t.Fatalf("%d drawings, want 4: %+v", len(ds), ds)
	}
	if d := ds[0]; d.Picture == nil || d.Picture.Source == nil || d.Name != "Logo" || d.From.Row != 2 || d.From.Column != 1 || math.Abs(d.From.DX-0.96) > 1e-9 || math.Abs(d.From.DY-1.8) > 1e-9 || d.To == nil || *d.To != (sheet.Anchor{Row: 5, Column: 3}) {
		t.Errorf("picture %+v", d)
	}
	if d := ds[1]; d.Chart == nil || d.Picture != nil || d.Width != 20 || d.Height != 10 || d.To != nil {
		t.Errorf("chart %+v", d)
	}
	if d := ds[2]; !d.Absolute || d.X != 10 || d.Y != 20 || d.Width != 10 || d.Picture == nil || d.Picture.Vector == nil {
		t.Errorf("shape %+v", d)
	} else if frags := d.Picture.Vector(context.Background(), typeset.Rect{Width: 10, Height: 10}); len(frags) != 1 {
		t.Errorf("shape fragments %+v", frags)
	}
	if ds[0].Shape || ds[1].Shape || !ds[2].Shape || !ds[3].Shape {
		t.Errorf("shapes alone %v %v %v %v, want the oval and the group", ds[0].Shape, ds[1].Shape, ds[2].Shape, ds[3].Shape)
	}
	if ds[0].Alt != "Company logo" || ds[0].Decorative || ds[1].Alt != "Sales" || ds[2].Alt != "" || !ds[3].Decorative {
		t.Errorf("descriptions %q %q %q, decorative %v %v", ds[0].Alt, ds[1].Alt, ds[2].Alt, ds[0].Decorative, ds[3].Decorative)
	}
	if ds[0].Href != "file:///C:/TEMP/a.xlsx" || ds[1].Href != "#S!A1" {
		t.Errorf("links %q %q, want the picture's external one and the chart's place", ds[0].Href, ds[1].Href)
	}
	if d := ds[3]; d.Name != "Group" || d.Picture == nil {
		t.Errorf("group %+v", d)
	}
	if hasWarning(warnings, "star5 shape is drawn as its bounding box") || !hasWarning(warnings, "the chart has no chart type the reader draws") {
		t.Errorf("warnings %v", warnings)
	}
}

// TestRead_AnchorOffsets checks an anchor's offsets as Excel prints them:
// in screen pixels of 9,525 EMU, each the points its column or row prints
// a pixel at, truncated to a printer pixel ([reader.anchorOf]). A Calibri
// 11 book prints 48.5 pixels into a column 39 points in, 7 into a row 5.04.
func TestRead_AnchorOffsets(t *testing.T) {
	t.Parallel()
	drawing := `<xdr:wsDr ` + drawingNS + `><xdr:twoCellAnchor><xdr:from><xdr:col>3</xdr:col><xdr:colOff>461962</xdr:colOff><xdr:row>5</xdr:row><xdr:rowOff>66675</xdr:rowOff></xdr:from>` +
		`<xdr:to><xdr:col>10</xdr:col><xdr:colOff>423862</xdr:colOff><xdr:row>33</xdr:row><xdr:rowOff>28575</xdr:rowOff></xdr:to>` +
		`<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="P"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rIdImg"/></xdr:blipFill><xdr:spPr><a:prstGeom prst="rect"/></xdr:spPr></xdr:pic><xdr:clientData/></xdr:twoCellAnchor></xdr:wsDr>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}}, strings.Replace(minimalStyles, "Test Sans", "Carlito", 1), "", "", map[string]string{
		"xl/drawings/drawing1.xml": drawing,
		"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rIdImg" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/></Relationships>`,
		"xl/media/image1.png": pngBytes(t),
	})
	doc, _, err := load(context.Background(), bytes.NewReader(zipFiles(t, files)), pinnedFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 1 || ds[0].To == nil {
		t.Fatalf("drawings %+v", ds)
	}
	for _, c := range []struct {
		name      string
		got, want float64
	}{
		{"from x", ds[0].From.DX, 39}, {"from y", ds[0].From.DY, 5.04},
		{"to x", ds[0].To.DX, 35.76}, {"to y", ds[0].To.DY, 2.16},
	} {
		if math.Abs(c.got-c.want) > 1e-6 {
			t.Errorf("%s: %v points, want %v", c.name, c.got, c.want)
		}
	}
}

// TestRead_ShapeText checks a text box's paragraphs drawn over its shape:
// aligned, anchored and in its runs' sizes and colours, set by the
// paragraph and its runs or by the text body's list style (see
// [levelStyle]); the drawing holds the text it shows, which its Figure
// carries (sheet.Drawing.Text).
func TestRead_ShapeText(t *testing.T) {
	t.Parallel()
	red := `<a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>`
	for _, body := range []string{
		`<a:p><a:pPr algn="r"/><a:r><a:rPr sz="2000" b="1">` + red + `</a:rPr><a:t>Hi</a:t></a:r></a:p>`,
		`<a:lstStyle><a:lvl1pPr algn="r"><a:defRPr sz="2000" b="1">` + red + `</a:defRPr></a:lvl1pPr></a:lstStyle><a:p><a:r><a:rPr/><a:t>Hi</a:t></a:r></a:p>`,
	} {
		shapeTextCase(t, body)
	}
}

// shapeTextCase checks that the text body body draws "Hi" in 20-point red
// text, right-aligned at the bottom of its 200 by 100 point box.
func shapeTextCase(t *testing.T, body string) {
	t.Helper()
	drawing := `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/>` +
		`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Box"/><xdr:cNvSpPr txBox="1"/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
		`<xdr:txBody><a:bodyPr lIns="0" tIns="0" rIns="0" bIns="0" anchor="b"/>` + body + `</xdr:txBody></xdr:sp>` +
		`<xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": drawing})
	doc, _ := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 1 || ds[0].Picture == nil || ds[0].Picture.Vector == nil {
		t.Fatalf("drawings %+v", ds)
	}
	if !ds[0].Shape || ds[0].Text != "Hi" {
		t.Errorf("shape %v, text %q, want a shape showing \"Hi\"", ds[0].Shape, ds[0].Text)
	}
	frags := ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
	var texts []*typeset.Text
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Text:
				texts = append(texts, f)
			case *typeset.Group:
				walk(f.Content)
			}
		}
	}
	walk(frags)
	if len(texts) != 1 {
		t.Fatalf("%d text runs, want 1", len(texts))
	}
	tx := texts[0]
	if tx.Size != 20 || tx.Color != (typeset.Color{R: 1, A: 1}) || tx.Origin.X != 180 || tx.Origin.Y <= 80 || tx.Origin.Y >= 100 {
		t.Errorf("%s: run at %+v size %v colour %+v, want 20-point red text right-aligned at the bottom", body, tx.Origin, tx.Size, tx.Color)
	}
}

// TestRead_ShapeTextUnderline checks that a text box underlines the runs
// of a single underline alone, a bar from the run's first glyph to the
// next run, in the run's colour: Calibri's at Excel's metrics of the
// face, 1.20 points under the baseline and 0.72 thick at 11 points, a
// face whose underline was not measured 0.105 ems under it and 135/2048
// ems thick.
func TestRead_ShapeTextUnderline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		face       string
		gap, thick float64
	}{
		{"Calibri", 1.20, 0.72},
		{"Constantia", 0.105 * 11, 11 * 135.0 / 2048},
	} {
		latin := `<a:latin typeface="` + tc.face + `"/>`
		body := `<a:p><a:r><a:rPr sz="1100">` + latin + `</a:rPr><a:t>my </a:t></a:r><a:r><a:rPr sz="1100" b="1" u="sng">` + latin + `</a:rPr><a:t>styled</a:t></a:r>` +
			`<a:r><a:rPr sz="1100" u="none">` + latin + `</a:rPr><a:t> text</a:t></a:r></a:p>`
		drawing := `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/>` +
			`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Box"/><xdr:cNvSpPr txBox="1"/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
			`<xdr:txBody><a:bodyPr lIns="0" tIns="0" rIns="0" bIns="0"/>` + body + `</xdr:txBody></xdr:sp>` +
			`<xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}}, minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": drawing})
		doc, _ := readBytes(t, zipFiles(t, files))
		ds := doc.Sheets[0].Drawings
		if len(ds) != 1 || ds[0].Picture == nil || ds[0].Picture.Vector == nil {
			t.Fatalf("drawings %+v", ds)
		}
		var texts []*typeset.Text
		var bars []*typeset.Path
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch f := f.(type) {
				case *typeset.Text:
					texts = append(texts, f)
				case *typeset.Path:
					if f.Fill != nil {
						bars = append(bars, f)
					}
				case *typeset.Group:
					walk(f.Content)
				}
			}
		}
		walk(ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100}))
		if len(texts) != 3 || len(bars) != 1 {
			t.Fatalf("%s: %d runs and %d filled paths, want 3 and the underline", tc.face, len(texts), len(bars))
		}
		ops := bars[0].Ops
		x0, y0, x1, y1 := ops[0].P[0].X, ops[0].P[0].Y, ops[2].P[0].X, ops[2].P[0].Y
		base := texts[1].Origin.Y
		if math.Abs(x0-texts[1].Origin.X) > 1e-6 || math.Abs(x1-texts[2].Origin.X) > 1e-6 {
			t.Errorf("%s: underline from %.2f to %.2f, want under \"styled\", %.2f to %.2f", tc.face, x0, x1, texts[1].Origin.X, texts[2].Origin.X)
		}
		if math.Abs(y0-base-tc.gap) > 1e-6 || math.Abs(y1-y0-tc.thick) > 1e-6 {
			t.Errorf("%s: underline %.3f below the baseline, %.3f thick, want %.3f and %.3f", tc.face, y0-base, y1-y0, tc.gap, tc.thick)
		}
	}
}

// TestDrawing_ChartEx checks that an Office 2016 chart of the first kinds
// is read from its mc:Choice and that a funnel, whose Choice requires the
// later namespace, prints its Fallback shape, as Excel prints both.
func TestDrawing_ChartEx(t *testing.T) {
	drawingOf := func(prefix, ns string) string {
		return `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="254000" cy="127000"/>` +
			`<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><mc:Choice xmlns:` + prefix + `="` + ns + `" Requires="` + prefix + `">` +
			`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="2" name="Funnel"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr><xdr:xfrm/>` +
			`<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/drawing/2014/chartex"><cx:chart xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex" r:id="rIdX"/></a:graphicData></a:graphic></xdr:graphicFrame>` +
			`</mc:Choice><mc:Fallback><xdr:sp macro=""><xdr:nvSpPr><xdr:cNvPr id="0" name=""/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/></xdr:spPr></xdr:sp></mc:Fallback></mc:AlternateContent>` +
			`<xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	}
	drawing := drawingOf("cx1", "http://schemas.microsoft.com/office/drawing/2015/9/8/chartex")
	chartEx := `<cx:chartSpace xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex"><cx:chart><cx:plotArea><cx:plotAreaRegion>` +
		`<cx:series layoutId="funnel"><cx:dataId val="0"/></cx:series></cx:plotAreaRegion></cx:plotArea></cx:chart></cx:chartSpace>`
	parts := map[string]string{
		"xl/drawings/drawing1.xml": drawing,
		"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rIdX" Type="http://schemas.microsoft.com/office/2014/relationships/chartEx" Target="../charts/chartEx1.xml"/></Relationships>`,
		"xl/charts/chartEx1.xml": chartEx,
	}
	sheets := []testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}}
	doc, warnings := readBytes(t, zipFiles(t, workbookFiles(sheets, minimalStyles, "", "", parts)))
	if ds := doc.Sheets[0].Drawings; len(ds) != 1 || ds[0].Chart == nil || ds[0].Picture != nil {
		t.Errorf("drawings %+v, warnings %+v: want the Office 2016 chart read", ds, warnings)
	}
	parts["xl/drawings/drawing1.xml"] = drawingOf("cx2", "http://schemas.microsoft.com/office/drawing/2015/10/21/chartex")
	doc, _ = readBytes(t, zipFiles(t, workbookFiles(sheets, minimalStyles, "", "", parts)))
	if ds := doc.Sheets[0].Drawings; len(ds) != 1 || ds[0].Chart != nil || ds[0].Picture == nil {
		t.Errorf("drawings %+v: want the funnel's fallback shape", ds)
	}
	parts["xl/drawings/drawing1.xml"] = drawing
	delete(parts, "xl/drawings/_rels/drawing1.xml.rels")
	doc, _ = readBytes(t, zipFiles(t, workbookFiles(sheets, minimalStyles, "", "", parts)))
	if n := len(doc.Sheets[0].Drawings); n != 0 {
		t.Errorf("%d drawings for a chart whose part is missing, want none", n)
	}
}

// TestNumericLabelsHidden checks that an Office 2016 chart keeps the tick
// labels of a category axis of text alone, as Excel prints it.
func TestNumericLabelsHidden(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		s    chart.Series
		cats bool
	}{
		{"text categories", chart.Series{Categories: chart.Data{Values: []chart.Value{chart.Str("Start"), chart.Str("End")}}}, true},
		{"text categories through the workbook", chart.Series{Categories: chart.Data{Ref: "S!$A$1:$A$2"}}, true},
		{"numbered categories", chart.Series{Categories: chart.Data{Values: []chart.Value{chart.Num(1), chart.Num(2)}}}, false},
		{"no categories", chart.Series{}, false},
		{"bins", chart.Series{Categories: chart.Data{Values: []chart.Value{chart.Str("a")}}, Bins: &chart.Binning{}}, false},
	} {
		s := tc.s
		c := &chart.Chart{
			Groups:   []*chart.Group{{Series: []*chart.Series{&s}}},
			Axes:     []*chart.Axis{{Kind: chart.CategoryAxis}, {Kind: chart.ValueAxis}},
			Resolver: func(string) []chart.Value { return []chart.Value{chart.Str("Late")} },
		}
		numericLabelsHidden(c)
		if got := c.Axes[0].Labels != chart.LabelNone; got != tc.cats || c.Axes[1].Labels != chart.LabelNone {
			t.Errorf("%s: category labels shown %v, value labels %v; want %v and none", tc.name, got, c.Axes[1].Labels, tc.cats)
		}
	}
}

// TestGeneralLabelsFixed checks that the General values of an Office 2016
// chart's data labels take six decimals and that a stated format stays.
func TestGeneralLabelsFixed(t *testing.T) {
	t.Parallel()
	general := &chart.Series{Labels: chart.Labels{ShowValue: true}, Points: []chart.Point{{HasLabels: true}}}
	stated := &chart.Series{Labels: chart.Labels{ShowValue: true, Format: "0%"}}
	cached := &chart.Series{Labels: chart.Labels{ShowValue: true}, Values: chart.Data{Format: "#,##0"}}
	c := &chart.Chart{Groups: []*chart.Group{{Series: []*chart.Series{general, stated, cached}}}}
	generalLabelsFixed(c)
	if general.Labels.Format != "0.000000" || general.Points[0].Labels.Format != "0.000000" {
		t.Errorf("General labels in %q and %q, want 0.000000", general.Labels.Format, general.Points[0].Labels.Format)
	}
	if stated.Labels.Format != "0%" || cached.Labels.Format != "" {
		t.Errorf("stated labels in %q, cached-format labels in %q: want them kept", stated.Labels.Format, cached.Labels.Format)
	}
}

// TestRead_TurnedShapeDrawnWhole locks that a turned shape is drawn whole
// about the centre of its anchor's box, past that box, where an unturned
// one is clipped to it ([leaf.whole]).
func TestRead_TurnedShapeDrawnWhole(t *testing.T) {
	t.Parallel()
	shape := func(rot string) string {
		return `<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="254000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Bar"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr><a:xfrm rot="` + rot + `"><a:off x="0" y="0"/><a:ext cx="2540000" cy="254000"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></xdr:spPr></xdr:sp><xdr:clientData/></xdr:absoluteAnchor>`
	}
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` + shape("0") + shape("8100000") + `</xdr:wsDr>`})
	doc, _ := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 {
		t.Fatalf("%d drawings, want 2", len(ds))
	}
	for i, wantClip := range []bool{true, false} {
		frags := ds[i].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 20})
		g, ok := frags[0].(*typeset.Group)
		if clipped := ok && g.Clip != nil; len(frags) != 1 || clipped != wantClip {
			t.Errorf("drawing %d: fragments %+v, want clipped %v", i, frags, wantClip)
		}
	}
}

// TestRead_ShapeOutlineWhole locks that the clip of an unturned shape
// leaves room for its outline's outer half, which Excel prints past the
// anchor's box: a line along a row, of no height, keeps its width.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/bnc762542.xlsx prints a framed rectangle's
//     right and bottom edges whole and three connectors along their rows.
func TestRead_ShapeOutlineWhole(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}},
		minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="0"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Line"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="0"/></a:xfrm><a:prstGeom prst="line"/><a:ln w="25400"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln></xdr:spPr></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
	doc, _ := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 1 || ds[0].Picture == nil || ds[0].Picture.Vector == nil {
		t.Fatalf("drawings %+v, want one shape", ds)
	}
	frags := ds[0].Picture.Vector(context.Background(), typeset.Rect{X: 10, Y: 10, Width: 200})
	g, ok := frags[0].(*typeset.Group)
	if len(frags) != 1 || !ok || g.Clip == nil {
		t.Fatalf("fragments %+v, want one clipped group", frags)
	}
	top, bottom := g.Clip.Ops[0].P[0].Y, g.Clip.Ops[2].P[0].Y
	if top != 9 || bottom != 11 {
		t.Errorf("clip from %v to %v down, want 9 to 11: the line's 2 points", top, bottom)
	}
}

// TestRead_DrawingNotPrinted leaves out a drawing whose client data says
// it does not print with the sheet (ECMA-376 Part 1, 20.5.2.3
// fPrintsWithSheet), and keeps one that says it does or says nothing.
func TestRead_DrawingNotPrinted(t *testing.T) {
	t.Parallel()
	shape := func(name, client string) string {
		return `<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="254000" cy="127000"/>` +
			`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="` + name + `"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/>` +
			`<a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></xdr:spPr></xdr:sp>` + client + `</xdr:absoluteAnchor>`
	}
	drawing := `<xdr:wsDr ` + drawingNS + `>` + shape("Screen only", `<xdr:clientData fPrintsWithSheet="0"/>`) +
		shape("Printed", `<xdr:clientData fPrintsWithSheet="1"/>`) + shape("Plain", `<xdr:clientData/>`) + `</xdr:wsDr>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}}, minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": drawing})
	doc, _ := readBytes(t, zipFiles(t, files))
	if ds := doc.Sheets[0].Drawings; len(ds) != 2 {
		t.Errorf("%d drawings, want the two that print", len(ds))
	}
}

// TestRead_ChartUserShapes draws the shapes a chart's drawing part
// anchors by fractions of the chart over the chart, in its box, leaves
// out a shape of absolute size with a warning, and stops at
// [ooxml.MaxChartShapes] anchors.
func TestRead_ChartUserShapes(t *testing.T) {
	t.Parallel()
	cdr := `xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:cdr="http://schemas.openxmlformats.org/drawingml/2006/chartDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	rel := func(x0, y0, x1, y1 string) string {
		return `<cdr:relSizeAnchor><cdr:from><cdr:x>` + x0 + `</cdr:x><cdr:y>` + y0 + `</cdr:y></cdr:from><cdr:to><cdr:x>` + x1 + `</cdr:x><cdr:y>` + y1 + `</cdr:y></cdr:to>` +
			`<cdr:sp macro="" textlink=""><cdr:nvSpPr><cdr:cNvPr id="2" name="Box"/><cdr:cNvSpPr/></cdr:nvSpPr><cdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm>` +
			`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></cdr:spPr></cdr:sp></cdr:relSizeAnchor>`
	}
	abs := `<cdr:absSizeAnchor><cdr:from><cdr:x>0</cdr:x><cdr:y>0</cdr:y></cdr:from><cdr:ext cx="12700" cy="12700"/><cdr:sp macro="" textlink=""><cdr:nvSpPr><cdr:cNvPr id="3" name="Abs"/><cdr:cNvSpPr/></cdr:nvSpPr>` +
		`<cdr:spPr><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></cdr:spPr></cdr:sp></cdr:absSizeAnchor>`
	read := func(shapes string) (*sheet.Drawing, []typeset.Warning) {
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}}, minimalStyles, "", "", map[string]string{
			"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/>` +
				`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="4" name="Chart 1"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr><xdr:xfrm/>` +
				`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart r:id="rIdChart"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`,
			"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rIdChart" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart" Target="../charts/chart1.xml"/></Relationships>`,
			"xl/charts/chart1.xml": `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"/>`,
			"xl/charts/_rels/chart1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rIdU" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chartUserShapes" Target="../drawings/drawing2.xml"/></Relationships>`,
			"xl/drawings/drawing2.xml": `<c:userShapes ` + cdr + `>` + shapes + `</c:userShapes>`,
		})
		doc, warnings := readBytes(t, zipFiles(t, files))
		return &doc.Sheets[0].Drawings[0], warnings
	}
	d, warnings := read(rel("0.5", "0.25", "0.75", "0.75") + abs)
	if d.Chart == nil || d.Overlay == nil || d.Overlay.Vector == nil {
		t.Fatalf("drawing %+v, want the chart and its shapes", d)
	}
	frags := d.Overlay.Vector(context.Background(), typeset.Rect{X: 10, Y: 20, Width: 200, Height: 100})
	var box typeset.Rect
	found := false
	walkFragments(frags, func(f typeset.Fragment) {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil && !found {
			box, found = pathBounds(p), true
		}
	})
	if want := (typeset.Rect{X: 110, Y: 45, Width: 50, Height: 50}); !found || math.Abs(box.X-want.X)+math.Abs(box.Y-want.Y)+math.Abs(box.Width-want.Width)+math.Abs(box.Height-want.Height) > 1e-6 {
		t.Errorf("shape at %+v, want %+v: its fractions of the chart's box", box, want)
	}
	if !hasWarning(warnings, "absolute size") || hasWarning(warnings, "shapes drawn over a chart are not drawn") {
		t.Errorf("warnings %v, want the absolute shape reported alone", warnings)
	}
	many := strings.Repeat(rel("0", "0", "0.1", "0.1"), ooxml.MaxChartShapes+1)
	if _, warnings := read(many); !hasWarning(warnings, "more than") {
		t.Errorf("warnings %v, want the cap reported", warnings)
	}
}

// walkFragments calls f on each fragment of frags and of the groups among
// them.
func walkFragments(frags []typeset.Fragment, f func(typeset.Fragment)) {
	for _, fr := range frags {
		f(fr)
		if g, ok := fr.(*typeset.Group); ok {
			walkFragments(g.Content, f)
		}
	}
}

// pathBounds returns the box of the points of p's operations.
func pathBounds(p *typeset.Path) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range p.Ops {
		n := 1
		if op.Kind == typeset.CurveTo {
			n = 3
		}
		if op.Kind == typeset.ClosePath {
			n = 0
		}
		for _, pt := range op.P[:n] {
			x0, y0, x1, y1 = math.Min(x0, pt.X), math.Min(y0, pt.Y), math.Max(x1, pt.X), math.Max(y1, pt.Y)
		}
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// TestRead_RunLineStrokesGlyphs checks that the line of a shape's text run
// strokes its glyph outlines over the text: a solid line in its colour,
// over glyphs left unfilled by noFill, which stay invisible text, and a
// gradient line as a shading.
func TestRead_RunLineStrokesGlyphs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rPr string
		invisible bool
		shading   bool
	}{
		{"solid", `<a:ln w="25400"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:ln><a:noFill/>`, true, false},
		{"gradient", `<a:ln w="25400"><a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill></a:ln><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>`, false, true},
		{"none", `<a:ln w="25400"><a:noFill/></a:ln>`, false, false},
	} {
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}},
			minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
				`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
				`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
				`<xdr:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="4000">` + tc.rPr + `</a:rPr><a:t>T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
		doc, _ := readBytes(t, zipFiles(t, files))
		frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
		var text *typeset.Text
		lines, shaded := 0, false
		var walk func(frags []typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Text:
					text = v
				case *typeset.Path:
					if text == nil {
						continue
					}
					if v.Fill != nil && v.Fill.Shading != nil {
						shaded = true
						lines++
					} else if v.Fill != nil && v.Fill.Color.R > 0.9 && v.Fill.Color.G < 0.1 || v.Stroke != nil && v.Stroke.Color.R > 0.9 && v.Stroke.Color.G < 0.1 {
						lines++
					}
				}
			}
		}
		walk(frags)
		if text == nil {
			t.Fatalf("%s: no text", tc.name)
		}
		if text.Invisible != tc.invisible {
			t.Errorf("%s: text invisible %v, want %v", tc.name, text.Invisible, tc.invisible)
		}
		if want := tc.name != "none"; (lines > 0) != want || shaded != tc.shading {
			t.Errorf("%s: %d line paths over the text, shaded %v; want lines %v, shaded %v", tc.name, lines, shaded, want, tc.shading)
		}
	}
}

// TestRead_RunEffectsUnderGlyphs checks that a shape's text run draws its
// outer shadow, glow and reflection as bitmaps under its glyphs, the
// shadow below them, the reflection's under the baseline, a run without
// an effect list none, and a run of an empty effect list over a level's
// default effects none either.
func TestRead_RunEffectsUnderGlyphs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, lst, rPr string
		images         int
	}{
		{"shadow", "", `<a:effectLst><a:outerShdw blurRad="50800" dist="127000" dir="5400000"><a:srgbClr val="000000"><a:alpha val="40000"/></a:srgbClr></a:outerShdw></a:effectLst>`, 1},
		{"glow", "", `<a:effectLst><a:glow rad="101600"><a:srgbClr val="FF0000"/></a:glow></a:effectLst>`, 1},
		{"reflection", "", `<a:effectLst><a:reflection blurRad="6350" stA="50000" endA="300" endPos="55000" dir="5400000" sy="-100000" algn="bl" rotWithShape="0"/></a:effectLst>`, 1},
		{"level", `<a:lstStyle><a:lvl1pPr><a:defRPr><a:effectLst><a:outerShdw blurRad="50800" dist="127000" dir="5400000"><a:srgbClr val="000000"/></a:outerShdw></a:effectLst></a:defRPr></a:lvl1pPr></a:lstStyle>`, "", 1},
		{"empty over level", `<a:lstStyle><a:lvl1pPr><a:defRPr><a:effectLst><a:outerShdw blurRad="50800" dist="127000" dir="5400000"><a:srgbClr val="000000"/></a:outerShdw></a:effectLst></a:defRPr></a:lvl1pPr></a:lstStyle>`, `<a:effectLst/>`, 0},
		{"none", "", "", 0},
	} {
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}},
			minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
				`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
				`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
				`<xdr:txBody><a:bodyPr/>` + tc.lst + `<a:p><a:r><a:rPr sz="4000">` + tc.rPr + `</a:rPr><a:t>T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
		doc, _ := readBytes(t, zipFiles(t, files))
		frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
		var text *typeset.Text
		var images []*typeset.Image
		var walk func(frags []typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Text:
					text = v
				case *typeset.Image:
					if text != nil {
						t.Errorf("%s: an effect bitmap over the glyphs", tc.name)
					}
					images = append(images, v)
				}
			}
		}
		walk(frags)
		if text == nil {
			t.Fatalf("%s: no text", tc.name)
		}
		if len(images) != tc.images {
			t.Fatalf("%s: %d effect bitmaps, want %d", tc.name, len(images), tc.images)
		}
		if tc.images == 0 {
			continue
		}
		im := images[0]
		if im.Parent != nil {
			t.Errorf("%s: the bitmap has a structure parent, want an artifact", tc.name)
		}
		mid := im.Rect.Y + im.Rect.Height/2
		switch tc.name {
		case "shadow":
			// The glyph T stands 40 pt tall over its baseline; a shadow
			// moved 10 pt down at (40/72)^0.69 is centred about 6.7 pt
			// under the glyphs' middle.
			if want := text.Origin.Y - 0.33*40 + 3; mid < want {
				t.Errorf("shadow centred at %.2f, want under %.2f", mid, want)
			}
		case "reflection":
			if mid < text.Origin.Y {
				t.Errorf("reflection centred at %.2f, want under the baseline %.2f", mid, text.Origin.Y)
			}
		case "glow":
			if im.Rect.Width < 4 || im.Rect.Height < 25 {
				t.Errorf("glow bitmap %v, want around the glyph", im.Rect)
			}
		}
	}
}

// TestRead_RunFillPaintsGlyphs checks that a shape's text run filled with
// a gradient or a pattern paints its glyph outlines with it over its
// text, made invisible, a gradient across the run's advance, its leading
// space included, and that a solid run stays visible text.
func TestRead_RunFillPaintsGlyphs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rPr string
		invisible bool
		shaded    bool
		pattern   bool
	}{
		{"gradient", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="0"/></a:gradFill>`, true, true, false},
		{"pattern", `<a:pattFill prst="dkUpDiag"><a:fgClr><a:srgbClr val="FF0000"/></a:fgClr><a:bgClr><a:srgbClr val="00FF00"/></a:bgClr></a:pattFill>`, true, false, true},
		{"solid", `<a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>`, false, false, false},
	} {
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}},
			minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
				`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
				`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
				`<xdr:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="4000">` + tc.rPr + `</a:rPr><a:t> T</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
		doc, _ := readBytes(t, zipFiles(t, files))
		frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
		var text *typeset.Text
		shaded, red, green := false, false, false
		var axis, width float64
		var walk func(frags []typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Text:
					text = v
					if len(v.Glyphs) > 1 {
						width = v.Glyphs[1].X - v.Glyphs[0].X
					}
				case *typeset.Path:
					if text == nil {
						continue
					}
					var c typeset.Color
					switch {
					case v.Fill != nil:
						shaded = shaded || v.Fill.Shading != nil
						if sh := v.Fill.Shading; sh != nil {
							m := sh.Transform
							if m == (typeset.Matrix{}) {
								m = typeset.Identity
							}
							axis = math.Abs(m.A*(sh.To.X-sh.From.X) + m.C*(sh.To.Y-sh.From.Y))
						}
						c = v.Fill.Color
					case v.Stroke != nil:
						c = v.Stroke.Color
					}
					red = red || c.R > 0.9 && c.G < 0.1
					green = green || c.G > 0.4 && c.R < 0.1
				}
			}
		}
		walk(frags)
		if text == nil {
			t.Fatalf("%s: no text", tc.name)
		}
		if text.Invisible != tc.invisible {
			t.Errorf("%s: text invisible %v, want %v", tc.name, text.Invisible, tc.invisible)
		}
		if shaded != tc.shaded {
			t.Errorf("%s: shaded outlines %v, want %v", tc.name, shaded, tc.shaded)
		}
		if tc.shaded && math.Abs(axis-2*width) > 1e-6 {
			t.Errorf("%s: gradient %.2f points across, want the run's advance, its space and its letter, %.2f", tc.name, axis, 2*width)
		}
		if pattern := red && green; pattern != tc.pattern {
			t.Errorf("%s: pattern of both colours over the text %v, want %v", tc.name, pattern, tc.pattern)
		}
	}
}

// TestRead_ShapeTextVertical checks that a text box of vert text turns
// its lines a quarter turn clockwise, read down from the box's top and
// stacked from its right side, one of vert270 a quarter turn
// counter-clockwise, read up from its bottom and stacked from its left
// side, and that the stacked kinds are set horizontal with a warning.
func TestRead_ShapeTextVertical(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		vert string
		// right and low say where the first glyph's origin lies in the
		// 200 by 100 point box: on its right or left half, its lower or
		// upper half; turned is the sine of the text's turn.
		right, low bool
		turned     float64
		warned     bool
	}{
		{vert: "horz", right: false, low: false},
		{vert: "vert", right: true, low: false, turned: 1},
		{vert: "eaVert", right: true, low: false, turned: 1},
		{vert: "vert270", right: false, low: true, turned: -1},
		{vert: "wordArtVert", right: false, low: false, warned: true},
	} {
		drawing := `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/>` +
			`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Box"/><xdr:cNvSpPr txBox="1"/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
			`<xdr:txBody><a:bodyPr vert="` + tc.vert + `" lIns="0" tIns="0" rIns="0" bIns="0"/><a:p><a:r><a:rPr sz="1100"/><a:t>AB</a:t></a:r></a:p></xdr:txBody></xdr:sp>` +
			`<xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}}, minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": drawing})
		doc, warnings := readBytes(t, zipFiles(t, files))
		ds := doc.Sheets[0].Drawings
		if len(ds) != 1 || ds[0].Picture == nil || ds[0].Picture.Vector == nil {
			t.Fatalf("%s: drawings %+v", tc.vert, ds)
		}
		warned := false
		for _, w := range warnings {
			warned = warned || strings.Contains(w.Message, tc.vert)
		}
		if warned != tc.warned {
			t.Errorf("%s: warned %v, want %v (%v)", tc.vert, warned, tc.warned, warnings)
		}
		var origin typeset.Point
		var sin float64
		found := false
		var walk func([]typeset.Fragment, typeset.Matrix)
		walk = func(fs []typeset.Fragment, m typeset.Matrix) {
			for _, f := range fs {
				switch f := f.(type) {
				case *typeset.Text:
					if !found {
						found = true
						origin = typeset.Point{X: m.A*f.Origin.X + m.C*f.Origin.Y + m.E, Y: m.B*f.Origin.X + m.D*f.Origin.Y + m.F}
						sin = m.B
					}
				case *typeset.Group:
					g := m
					if f.Transform != (typeset.Matrix{}) {
						n := f.Transform
						g = typeset.Matrix{
							A: m.A*n.A + m.C*n.B, B: m.B*n.A + m.D*n.B,
							C: m.A*n.C + m.C*n.D, D: m.B*n.C + m.D*n.D,
							E: m.A*n.E + m.C*n.F + m.E, F: m.B*n.E + m.D*n.F + m.F,
						}
					}
					walk(f.Content, g)
				}
			}
		}
		walk(ds[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100}), typeset.Identity)
		if !found {
			t.Fatalf("%s: no text", tc.vert)
		}
		if (origin.X > 100) != tc.right || (origin.Y > 50) != tc.low || math.Abs(sin-tc.turned) > 1e-9 {
			t.Errorf("%s: first glyph at %+v turned by sine %v, want right %v, low %v, sine %v", tc.vert, origin, sin, tc.right, tc.low, tc.turned)
		}
	}
}

// TestRead_RunCircleGradientIsACircle checks that a run filled with a
// circle path gradient is shaded by a circle about its box's centre,
// through its corners, the same radius across and down, and that a shape
// path gradient keeps the ellipse through the box's corners.
func TestRead_RunCircleGradientIsACircle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path   string
		circle bool
	}{
		{"circle", true},
		{"shape", false},
	} {
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}},
			minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
				`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="1270000"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="S"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
				`<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/><a:noFill/></xdr:spPr>` +
				`<xdr:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="4000"><a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst>` +
				`<a:path path="` + tc.path + `"><a:fillToRect l="50000" t="50000" r="50000" b="50000"/></a:path></a:gradFill></a:rPr><a:t>HHxgH</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`})
		doc, _ := readBytes(t, zipFiles(t, files))
		frags := doc.Sheets[0].Drawings[0].Picture.Vector(context.Background(), typeset.Rect{Width: 200, Height: 100})
		var sh *typeset.Shading
		var walk func(frags []typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Path:
					if v.Fill != nil && v.Fill.Shading != nil && v.Fill.Shading.Kind == typeset.Radial {
						sh = v.Fill.Shading
					}
				}
			}
		}
		walk(frags)
		if sh == nil {
			t.Fatalf("%s: no radial shading", tc.path)
		}
		m := sh.Transform
		if circle := math.Abs(m.A-m.D) < 1e-9 && m.B == 0 && m.C == 0; circle != tc.circle {
			t.Errorf("%s: shading matrix %+v, circle %v, want %v", tc.path, m, circle, tc.circle)
		}
		if tc.circle && !(m.A > 30) {
			// The half diagonal of a 40-point run of five letters is past
			// 30 points; the ellipse's half height is under it.
			t.Errorf("%s: radius %.2f, want the run box's half diagonal", tc.path, m.A)
		}
	}
}
