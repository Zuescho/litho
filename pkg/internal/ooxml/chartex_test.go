package ooxml

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// chartExXML wraps data and a chart's content in a chartex chart space.
func chartExXML(data, chartKids string) string {
	return `<cx:chartSpace xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
		`<cx:chartData>` + data + `</cx:chartData><cx:chart>` + chartKids + `</cx:chart></cx:chartSpace>`
}

// cxData returns a cx:data of id with categories and cached values.
func cxData(id, f string, cats []string, vals ...string) string {
	var b strings.Builder
	b.WriteString(`<cx:data id="` + id + `">`)
	if cats != nil {
		b.WriteString(`<cx:strDim type="cat"><cx:f>Sheet1!$A$2:$A$9</cx:f><cx:lvl ptCount="` + string(rune('0'+len(cats))) + `">`)
		for i, c := range cats {
			b.WriteString(`<cx:pt idx="` + string(rune('0'+i)) + `">` + c + `</cx:pt>`)
		}
		b.WriteString(`</cx:lvl></cx:strDim>`)
	}
	b.WriteString(`<cx:numDim type="val"><cx:f>` + f + `</cx:f>`)
	if vals != nil {
		b.WriteString(`<cx:lvl ptCount="` + string(rune('0'+len(vals))) + `" formatCode="General">`)
		for i, v := range vals {
			b.WriteString(`<cx:pt idx="` + string(rune('0'+i)) + `">` + v + `</cx:pt>`)
		}
		b.WriteString(`</cx:lvl>`)
	}
	b.WriteString(`</cx:numDim></cx:data>`)
	return b.String()
}

const cxAxes = `<cx:axis id="0"><cx:catScaling gapWidth="0.5"/><cx:majorTickMarks type="in"/><cx:tickLabels/></cx:axis>` +
	`<cx:axis id="1"><cx:valScaling max="10" min="auto"/><cx:majorGridlines/><cx:tickLabels/><cx:numFmt formatCode="0.0" sourceLinked="0"/></cx:axis>`

// readChartEx parses xml and reads its chart, failing the test on an error.
func readChartEx(t *testing.T, xml string, names map[string]string) *chart.Chart {
	t.Helper()
	root, err := Parse(context.Background(), []byte(xml), nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	c, err := ChartExFromElement(root, nil, ChartOptions{}, names)
	if err != nil {
		t.Fatalf("ChartExFromElement: %v", err)
	}
	return c
}

func TestChartExFromElement_Unsupported(t *testing.T) {
	title := `<cx:title pos="t" align="ctr" overlay="0"><cx:txPr><a:bodyPr/><a:p><a:pPr><a:defRPr/></a:pPr><a:r><a:rPr sz="1400" b="0"/><a:t>Funnel!</a:t></a:r></a:p></cx:txPr></cx:title>`
	xml := chartExXML(cxData("0", "Sheet1!$B$2:$B$4", []string{"a", "b", "c"}, "4", "5", "7")+cxData("1", "Sheet1!$C$2:$C$4", nil, "1", "2", "3"),
		title+`<cx:plotArea><cx:plotAreaRegion>`+
			`<cx:series layoutId="regionMap"><cx:tx><cx:txData><cx:f>Sheet1!$B$1</cx:f><cx:v>Stages</cx:v></cx:txData></cx:tx><cx:dataId val="0"/></cx:series>`+
			`<cx:series layoutId="regionMap"><cx:dataId val="1"/></cx:series>`+
			`</cx:plotAreaRegion>`+cxAxes+`</cx:plotArea><cx:legend pos="t" align="ctr" overlay="0"/>`)
	c := readChartEx(t, xml, nil)
	if len(c.Groups) != 1 || c.Groups[0].Kind != chart.Unsupported || len(c.Groups[0].Series) != 2 {
		t.Fatalf("groups = %+v, want one unsupported group of two series", c.Groups)
	}
	g := c.Groups[0]
	if s := g.Series[0]; s.Name != "Stages" || s.Values.Len() != 3 || s.Categories.Len() != 3 || s.Categories.Values[1].Text != "b" {
		t.Errorf("first series = %+v", s)
	}
	if s := g.Series[1]; s.Name != "Series2" {
		t.Errorf("second series named %q, want Series2, as Office names it", s.Name)
	}
	if c.Notice == nil || c.Notice.Text != NoticeUnsupported || c.Notice.Style.Families[0] != "Liberation Serif" || c.Notice.Style.Size != 10 {
		t.Errorf("notice = %+v", c.Notice)
	}
	if c.Title == nil || c.Title.Text != "Funnel!" || c.Title.Style.Size != 14 || c.Title.Style.Bold {
		t.Errorf("title = %+v, want the text of its txPr in 14 points", c.Title)
	}
	if c.Legend == nil || c.Legend.Position != chart.LegendTop {
		t.Errorf("legend = %+v", c.Legend)
	}
	x, y := c.Axes[g.XAxis], c.Axes[g.YAxis]
	if x.Deleted || x.BetweenCategories || x.MajorTicks != chart.TickIn || x.MinorTicks != chart.TickNone {
		t.Errorf("category axis = %+v", x)
	}
	if y.Deleted || y.Max != 10 || !math.IsNaN(y.Min) || y.Format != "0.0" || y.MajorGrid != nil || y.Position != chart.AxisLeft {
		t.Errorf("value axis = %+v, want no gridlines for a chart of two series", y)
	}
	if math.Abs(y.Line.Width-0.51) > 0.01 {
		t.Errorf("axis line %v points wide, want 0.51", y.Line.Width)
	}
	if g.GapWidth != 50 {
		t.Errorf("gap width = %v, want 50", g.GapWidth)
	}
}

func TestChartExFromElement_Histogram(t *testing.T) {
	xml := chartExXML(cxData("0", "_xlchart.v1.0", nil),
		`<cx:title><cx:tx><cx:txData><cx:v>Chart Title</cx:v></cx:txData></cx:tx></cx:title><cx:plotArea><cx:plotAreaRegion>`+
			`<cx:series layoutId="clusteredColumn"><cx:dataId val="0"/><cx:layoutPr><cx:binning intervalClosed="r"><cx:binSize val="2.5"/></cx:binning></cx:layoutPr></cx:series>`+
			`</cx:plotAreaRegion><cx:axis id="0"><cx:catScaling gapWidth="0"/><cx:tickLabels/></cx:axis><cx:axis id="1"><cx:valScaling/><cx:majorGridlines/></cx:axis></cx:plotArea>`)
	c := readChartEx(t, xml, map[string]string{"_xlchart.v1.0": "Sheet1!$A$1:$A$5"})
	g := c.Groups[0]
	if g.Kind != chart.Bar || g.GapWidth != 0 || c.Notice != nil {
		t.Errorf("group = %+v, notice %v: want bars without a notice", g, c.Notice)
	}
	s := g.Series[0]
	if s.Bins == nil || s.Bins.Width != 2.5 || s.Values.Ref != "Sheet1!$A$1:$A$5" || s.Name != "Series1" {
		t.Errorf("series = %+v, want bins 2.5 wide over the defined name's range", s)
	}
	if !c.Axes[0].BetweenCategories || c.Axes[1].MajorGrid == nil {
		t.Errorf("axes = %+v %+v", c.Axes[0], c.Axes[1])
	}
	if !hasWarning(c, warn.ChartNoCache) {
		t.Errorf("warnings %+v lack %s", c.Warnings, warn.ChartNoCache)
	}
}

func TestChartExFromElement_ClusteredColumn(t *testing.T) {
	region := `<cx:series layoutId="clusteredColumn"><cx:dataId val="0"/><cx:layoutPr><cx:aggregation/></cx:layoutPr></cx:series>`
	c := readChartEx(t, chartExXML(cxData("0", "", []string{"a", "b", "a"}, "1", "2", "3"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion>`+cxAxes+`</cx:plotArea>`), nil)
	g := c.Groups[0]
	if g.Kind != chart.Bar || c.Notice != nil || len(c.Groups) != 1 {
		t.Fatalf("groups %+v, notice %v: want one column group without a notice", c.Groups, c.Notice)
	}
	if s := g.Series[0]; s.Bins != nil || s.Arrange != (chart.Arrangement{Aggregate: true}) {
		t.Errorf("series %+v, want its categories aggregated, unsorted and not binned", s)
	}
}

func TestChartExFromElement_Pareto(t *testing.T) {
	region := `<cx:series layoutId="clusteredColumn"><cx:dataId val="0"/><cx:layoutPr><cx:aggregation/></cx:layoutPr></cx:series>` +
		`<cx:series layoutId="paretoLine" ownerIdx="0"><cx:tx><cx:txData><cx:v>Cumulative</cx:v></cx:txData></cx:tx><cx:dataId val="0"/><cx:axisId val="2"/></cx:series>`
	axes := cxAxes + `<cx:axis id="2"><cx:valScaling max="1" min="0"/><cx:units unit="percentage"/><cx:tickLabels/></cx:axis>`
	c := readChartEx(t, chartExXML(cxData("0", "", []string{"a", "b", "c"}, "1", "5", "3"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion>`+axes+`</cx:plotArea>`), nil)
	if len(c.Groups) != 2 || c.Notice != nil {
		t.Fatalf("groups %+v, notice %v: want columns and a line, no notice", c.Groups, c.Notice)
	}
	cols, line := c.Groups[0], c.Groups[1]
	if cols.Kind != chart.Bar || len(cols.Series) != 1 || cols.Series[0].Arrange != (chart.Arrangement{Aggregate: true, Descending: true}) {
		t.Errorf("columns %+v, want one series aggregated and sorted", cols)
	}
	s := line.Series[0]
	if line.Kind != chart.Line || line.YAxis != 2 || s.Arrange != (chart.Arrangement{Aggregate: true, Descending: true, Cumulative: true}) || !s.NoLegend || s.Values.Len() != 3 || s.Name != "Cumulative" {
		t.Errorf("line %+v, series %+v: want the cumulative share on the third axis, out of the legend", line, s)
	}
	if s.Border == nil || s.Border.Width != 0.75 || s.Marker.Symbol != chart.MarkerNone {
		t.Errorf("line %+v, marker %+v: want a 0.75 pt line without markers", s.Border, s.Marker)
	}
	a := c.Axes[2]
	if a.Position != chart.AxisRight || a.Min != 0 || a.Max != 1 || a.Format != "0%" || a.MajorGrid != nil {
		t.Errorf("percentage axis %+v, want 0 to 100%% at the right, no gridlines", a)
	}
}

func TestChartExFromElement_MissingAxesAndNotChartEx(t *testing.T) {
	c := readChartEx(t, chartExXML(cxData("0", "", nil, "1"), `<cx:plotArea><cx:plotAreaRegion><cx:series layoutId="treemap"><cx:dataId val="0"/></cx:series></cx:plotAreaRegion></cx:plotArea>`), nil)
	if !c.Axes[0].Deleted || !c.Axes[1].Deleted {
		t.Errorf("axes = %+v %+v, want both missing", c.Axes[0], c.Axes[1])
	}
	root := mustParse(t, chartXML("", "", ""))
	if _, err := ChartExFromElement(root, nil, ChartOptions{}, nil); !errors.Is(err, office.ErrMalformed) {
		t.Errorf("a c:chartSpace read as a chartex chart: %v, want office.ErrMalformed", err)
	}
}

func TestParseChartEx_DefinedNamesAndTheme(t *testing.T) {
	files := map[string]string{
		"[Content_Types].xml": contentTypes,
		"_rels/.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml": `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><definedNames>` +
			`<definedName name="_xlchart.v1.0" hidden="1">Sheet1!$C$4:$C$15</definedName><definedName name="_xlchart.v1.0" localSheetId="0">Sheet1!$Z$1</definedName></definedNames></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme" Target="theme/theme1.xml"/></Relationships>`,
		"xl/theme/theme1.xml": `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:clrScheme name="x">` +
			`<a:dk1><a:srgbClr val="000000"/></a:dk1><a:lt1><a:srgbClr val="FFFFFF"/></a:lt1><a:accent1><a:srgbClr val="4472C4"/></a:accent1></a:clrScheme>` +
			`<a:fontScheme name="f"><a:majorFont><a:latin typeface="Calibri Light"/></a:majorFont><a:minorFont><a:latin typeface="Calibri"/></a:minorFont></a:fontScheme></a:themeElements></a:theme>`,
		"xl/charts/chartEx1.xml": chartExXML(cxData("0", "_xlchart.v1.0", nil), `<cx:plotArea><cx:plotAreaRegion><cx:series layoutId="boxWhisker"><cx:dataId val="0"/></cx:series></cx:plotAreaRegion>`+cxAxes+`</cx:plotArea>`),
	}
	pkg, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseChartEx(context.Background(), pkg, "xl/charts/chartEx1.xml")
	if err != nil {
		t.Fatal(err)
	}
	if ref := c.Groups[0].Series[0].Values.Ref; ref != "Sheet1!$C$4:$C$15" {
		t.Errorf("values' range = %q, want the workbook-wide defined name's", ref)
	}
	if got := c.Palette[0]; math.Abs(got.B-0xc4/255.0) > 1e-9 {
		t.Errorf("first automatic colour = %v, want the theme's accent1", got)
	}
	if c.Area.Border == nil {
		t.Error("a workbook's chart area has no border")
	}
	if _, err := ParseChartEx(context.Background(), pkg, "xl/charts/missing.xml"); !IsMissing(err) {
		t.Errorf("missing part: err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ParseChartEx(ctx, pkg, "xl/charts/chartEx1.xml"); err == nil {
		t.Error("a cancelled context reads the chart")
	}
}

// hasWarning reports a warning of code.
func hasWarning(c *chart.Chart, code warn.Code) bool {
	for _, w := range c.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

func TestChartExFromElement_Waterfall(t *testing.T) {
	series := func(layoutPr string) string {
		return chartExXML(cxData("0", "Sheet1!$B$2:$B$4", []string{"a", "b", "c"}, "4", "-1", "3"),
			`<cx:plotArea><cx:plotAreaRegion><cx:series layoutId="waterfall"><cx:dataLabels pos="outEnd"><cx:visibility seriesName="0" categoryName="0" value="1"/></cx:dataLabels><cx:dataId val="0"/>`+
				layoutPr+`</cx:series></cx:plotAreaRegion>`+cxAxes+`</cx:plotArea>`)
	}
	c := readChartEx(t, series(`<cx:layoutPr><cx:subtotals><cx:idx val="0"/><cx:idx val="2"/></cx:subtotals></cx:layoutPr>`), nil)
	g := c.Groups[0]
	if g.Kind != chart.Waterfall || c.Notice != nil || !c.Axes[0].BetweenCategories {
		t.Fatalf("group %+v, notice %v: want a waterfall drawn without a notice", g, c.Notice)
	}
	s := g.Series[0]
	if len(s.Subtotals) != 2 || s.Subtotals[1] != 2 {
		t.Errorf("subtotals %v, want [0 2]", s.Subtotals)
	}
	if s.Connector == nil || s.Connector.Width != 0.75 {
		t.Errorf("connector %+v, want a 0.75 pt line by default", s.Connector)
	}
	if !s.Labels.ShowValue || s.Labels.ShowCategory || s.Labels.Placement != chart.LabelOutsideEnd || !s.Labels.Flush {
		t.Errorf("labels %+v, want values outside the end, flush", s.Labels)
	}
	c = readChartEx(t, series(`<cx:layoutPr><cx:visibility connectorLines="0"/></cx:layoutPr>`), nil)
	if c.Groups[0].Series[0].Connector != nil {
		t.Errorf("connector %+v, want none when the series hides them", c.Groups[0].Series[0].Connector)
	}
}

func TestChartExFromElement_BoxWhisker(t *testing.T) {
	region := `<cx:series layoutId="boxWhisker"><cx:dataId val="0"/><cx:layoutPr><cx:visibility meanLine="1" meanMarker="0" nonoutliers="1" outliers="0"/><cx:statistics quartileMethod="exclusive"/></cx:layoutPr></cx:series>`
	xml := chartExXML(cxData("0", "Sheet1!$B$2:$B$4", []string{"a", "a", "b"}, "4", "5", "7"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion>`+cxAxes+`</cx:plotArea>`)
	c := readChartEx(t, xml, nil)
	g := c.Groups[0]
	if g.Kind != chart.BoxWhisker || c.Notice != nil {
		t.Fatalf("group %+v, notice %v: want boxes without a notice", g, c.Notice)
	}
	b := g.Series[0].Box
	if b == nil || !b.Exclusive || b.Mean || !b.MeanLine || b.Outliers || !b.Inner {
		t.Errorf("box %+v, want the file's method and visibilities", b)
	}
	if b.Line == nil || b.Line.Width != 0.75 || b.Line.Color != typeset.Black {
		t.Errorf("box line %+v, want a 0.75 pt black line without a chart style", b.Line)
	}
	// With a chart style whose data points are outlined in their colour,
	// the lines take that colour at 0.8 of each channel.
	ph := `<cs:lnRef idx="0"><cs:styleClr val="auto"/></cs:lnRef><cs:fillRef idx="0"><cs:styleClr val="auto"/></cs:fillRef><cs:effectRef idx="0"/><cs:fontRef idx="minor"><a:schemeClr val="tx1"/></cs:fontRef>` +
		`<cs:spPr><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:ln w="9525"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln></cs:spPr>`
	c = readStyledChartEx(t, xml, cxStyleXML("dataPoint", ph), cxColorStyle)
	s := c.Groups[0].Series[0]
	want := typeset.Color{R: 0.8, A: 1}
	if s.Box.Line == nil || math.Abs(s.Box.Line.Color.R-want.R) > 1e-9 || s.Border == nil || s.Border.Color != s.Box.Line.Color {
		t.Errorf("line %+v, outline %+v: want both 0.8 of the series' red", s.Box.Line, s.Border)
	}
	// Its outliers are the style's circle of five pixels, outlined by
	// the box's line inside them.
	marker := `<cs:lnRef idx="0"/><cs:fillRef idx="0"><cs:styleClr val="auto"/></cs:fillRef><cs:effectRef idx="0"/><cs:fontRef idx="minor"><a:schemeClr val="tx1"/></cs:fontRef>` +
		`<cs:spPr><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:ln w="9525"><a:solidFill><a:schemeClr val="lt1"/></a:solidFill></a:ln></cs:spPr>`
	style := cxStyleXML("dataPoint", ph, "dataPointMarker", marker) + ""
	style = strings.Replace(style, "</cs:chartStyle>", `<cs:dataPointMarkerLayout symbol="circle" size="5"/></cs:chartStyle>`, 1)
	c = readStyledChartEx(t, xml, style, cxColorStyle)
	m := c.Groups[0].Series[0].Marker
	if m.Symbol != chart.MarkerCircle || math.Abs(m.Size-3) > 1e-9 || m.Border == nil || m.Border.Color != c.Groups[0].Series[0].Box.Line.Color {
		t.Errorf("marker %+v, border %+v: want a 3 pt circle outlined by the box's line", m, m.Border)
	}
}

// TestChartExFromElement_BoxWhiskerNoVisibility shows the inner points, the
// mean's marker and the outliers of a box series that states no
// cx:visibility, as Excel prints them.
func TestChartExFromElement_BoxWhiskerNoVisibility(t *testing.T) {
	region := `<cx:series layoutId="boxWhisker"><cx:dataId val="0"/><cx:layoutPr><cx:statistics quartileMethod="exclusive"/></cx:layoutPr></cx:series>`
	c := readChartEx(t, chartExXML(cxData("0", "Sheet1!$B$2:$B$4", []string{"a", "a", "b"}, "4", "5", "7"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion>`+cxAxes+`</cx:plotArea>`), nil)
	if b := c.Groups[0].Series[0].Box; b == nil || !b.Inner || !b.Mean || !b.Outliers || b.MeanLine {
		t.Errorf("box %+v, want the inner points, the mean's marker and the outliers", b)
	}
}

func TestChartExFromElement_Funnel(t *testing.T) {
	region := `<cx:series layoutId="funnel"><cx:dataId val="0"/></cx:series>`
	c := readChartEx(t, chartExXML(cxData("0", "", []string{"a", "b"}, "4", "2"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion><cx:axis id="0"><cx:catScaling gapWidth="0.06"/><cx:tickLabels/></cx:axis></cx:plotArea>`), nil)
	g := c.Groups[0]
	if g.Kind != chart.Funnel || c.Notice != nil || g.GapWidth != 6 {
		t.Fatalf("group %+v, notice %v: want a funnel without a notice", g, c.Notice)
	}
	if x, y := c.Axes[g.XAxis], c.Axes[g.YAxis]; !x.Reverse || x.Position != chart.AxisLeft || !y.Deleted {
		t.Errorf("axes %+v %+v, want the categories down the left and no value axis", x, y)
	}
}

// TestChartExFromElement_HiddenSeries locks a hidden series out of the
// chart.
//
// # Corpus evidence
//
//   - libreoffice/pptx: PowerPoint draws funnel-pp1's first series alone
//     and lists it alone in the legend, its two others hidden.
func TestChartExFromElement_HiddenSeries(t *testing.T) {
	region := `<cx:series layoutId="funnel"><cx:dataId val="0"/></cx:series><cx:series layoutId="funnel" hidden="1"><cx:dataId val="0"/></cx:series>`
	c := readChartEx(t, chartExXML(cxData("0", "", []string{"a", "b"}, "4", "2"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion></cx:plotArea>`), nil)
	if n := len(c.Groups[0].Series); n != 1 {
		t.Errorf("reads %d series, want the one shown", n)
	}
}

func TestChartExFromElement_BinningBounds(t *testing.T) {
	region := `<cx:series layoutId="clusteredColumn"><cx:dataId val="0"/><cx:layoutPr><cx:binning intervalClosed="l" underflow="5" overflow="auto"><cx:binSize val="10"/></cx:binning></cx:layoutPr></cx:series>`
	c := readChartEx(t, chartExXML(cxData("0", "", nil, "1", "2"), `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion>`+cxAxes+`</cx:plotArea>`), nil)
	b := c.Groups[0].Series[0].Bins
	if b == nil || !b.ClosedLeft || !b.HasUnderflow || b.Underflow != 5 || b.HasOverflow || b.Width != 10 {
		t.Errorf("bins %+v, want closed on the left, an underflow at 5, no overflow", b)
	}
}

func TestChartExFromElement_Treemap(t *testing.T) {
	data := `<cx:data id="0"><cx:strDim type="cat"><cx:f>Sheet1!$A$2:$B$4</cx:f>` +
		`<cx:lvl ptCount="3"><cx:pt idx="0">Apples</cx:pt><cx:pt idx="1">Pears</cx:pt><cx:pt idx="2">Leeks</cx:pt></cx:lvl>` +
		`<cx:lvl ptCount="3"><cx:pt idx="0">Fruit</cx:pt><cx:pt idx="1">Fruit</cx:pt><cx:pt idx="2">Veg</cx:pt></cx:lvl></cx:strDim>` +
		`<cx:numDim type="size"><cx:f>Sheet1!$C$2:$C$4</cx:f><cx:lvl ptCount="3" formatCode="General"><cx:pt idx="0">3</cx:pt><cx:pt idx="1">2</cx:pt><cx:pt idx="2">1</cx:pt></cx:lvl></cx:numDim></cx:data>`
	for _, tc := range []struct {
		layout string
		kind   chart.Kind
	}{{"treemap", chart.Treemap}, {"sunburst", chart.Sunburst}} {
		region := `<cx:series layoutId="` + tc.layout + `"><cx:dataId val="0"/><cx:layoutPr><cx:parentLabelLayout val="banner"/></cx:layoutPr></cx:series>`
		c := readChartEx(t, chartExXML(data, `<cx:plotArea><cx:plotAreaRegion>`+region+`</cx:plotAreaRegion></cx:plotArea>`), nil)
		g := c.Groups[0]
		if g.Kind != tc.kind || c.Notice != nil {
			t.Fatalf("%s: group %+v, notice %v: want it drawn without a notice", tc.layout, g, c.Notice)
		}
		s := g.Series[0]
		h := s.Hierarchy
		if h == nil || len(h.Parents) != 1 || h.Parents[0].Len() != 3 || h.Parents[0].Values[2].Text != "Veg" {
			t.Fatalf("%s: hierarchy %+v, want the second level as the parents", tc.layout, h)
		}
		if s.Categories.Values[0].Text != "Apples" || s.Values.Len() != 3 {
			t.Errorf("%s: leaves %+v, values %+v", tc.layout, s.Categories, s.Values)
		}
		if !h.Banner {
			t.Errorf("%s: banner false, want the parent label layout's", tc.layout)
		}
	}
}
