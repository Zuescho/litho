package xlsx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_ConditionalFormats locks the reading of conditionalFormatting
// and cfRule: the ranges, each rule kind with its operands, priority and
// differential style, the thresholds of colour scales and data bars
// resolved over the range, a data bar's Excel 2010 extension, and the
// rules kept with their formula.
func TestRead_ConditionalFormats(t *testing.T) {
	t.Parallel()
	styles := minimalStyles + `<dxfs>` +
		`<dxf><font><b/><color rgb="FFFF0000"/></font><fill><patternFill><bgColor rgb="FF92D050"/></patternFill></fill></dxf>` +
		`<dxf><numFmt numFmtId="200" formatCode="0.000"/><border><bottom style="thin"><color rgb="FF0000FF"/></bottom></border></dxf>` +
		`</dxfs>`
	ws := `<sheetData>` +
		`<row r="1"><c r="A1"><v>1</v></c><c r="B1" t="inlineStr"><is><t>ab</t></is></c></row><row r="2"><c r="A2"><v>2</v></c></row>` +
		`<row r="3"><c r="A3"><v>3</v></c></row><row r="4"><c r="A4"><v>-1</v></c></row></sheetData>` +
		`<conditionalFormatting sqref="A1:A4 C1"><cfRule type="cellIs" dxfId="0" priority="2" operator="between" stopIfTrue="1"><formula>1</formula><formula>"x""y"</formula></cfRule>` +
		`<cfRule type="cellIs" dxfId="1" priority="1" operator="equal"><formula>$B$1</formula></cfRule>` +
		`<cfRule type="cellIs" priority="15" operator="equal"><formula>A2</formula></cfRule></conditionalFormatting>` +
		`<conditionalFormatting sqref="A1:A4"><cfRule type="containsText" priority="3" operator="containsText" text="ab"><formula>NOT(ISERROR(SEARCH("ab",A1)))</formula></cfRule>` +
		`<cfRule type="top10" priority="4" percent="1" rank="50"/><cfRule type="top10" priority="5" bottom="1" rank="2"/>` +
		`<cfRule type="aboveAverage" priority="6" aboveAverage="0"/><cfRule type="duplicateValues" priority="7"/><cfRule type="containsBlanks" priority="8"/>` +
		`<cfRule type="expression" priority="9"><formula>MOD(ROW(),2)=0</formula></cfRule><cfRule type="iconSet" priority="10"><iconSet><cfvo type="min"/></iconSet></cfRule>` +
		`<cfRule type="colorScale" priority="11"><colorScale><cfvo type="percentile" val="50"/><cfvo type="num" val="$A$2"/><color rgb="FFFF0000"/><color rgb="FF0000FF"/></colorScale></cfRule>` +
		`<cfRule type="colorScale" priority="12"><colorScale><cfvo type="num" val="$A$3"/><cfvo type="formula" val="$A$1*2"/><color rgb="FFFF0000"/><color rgb="FF0000FF"/></colorScale></cfRule>` +
		`<cfRule type="dataBar" priority="13"><dataBar><cfvo type="min"/><cfvo type="max"/><color rgb="FF638EC6"/></dataBar>` +
		`<extLst><ext uri="{B025F937-C7B1-47D3-B67F-A62EFF666E3E}" xmlns:x14="` + nsX14 + `"><x14:id>{1}</x14:id></ext></extLst></cfRule>` +
		`<cfRule type="dataBar" priority="14"><dataBar showValue="0"><cfvo type="percent" val="50"/><cfvo type="num" val="10"/><color rgb="FF00FF00"/></dataBar></cfRule>` +
		`</conditionalFormatting>` +
		`<extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}" xmlns:x14="` + nsX14 + `"><x14:conditionalFormattings><x14:conditionalFormatting xmlns:xm="` + nsXM + `">` +
		`<x14:cfRule type="dataBar" id="{1}"><x14:dataBar><x14:cfvo type="autoMin"/><x14:cfvo type="autoMax"/></x14:dataBar></x14:cfRule><xm:sqref>A1:A4</xm:sqref>` +
		`</x14:conditionalFormatting><x14:conditionalFormatting xmlns:xm="` + nsXM + `"><x14:cfRule type="beginsWith" priority="16" operator="beginsWith" id="{2}">` +
		`<xm:f>LEFT(A1,LEN('S'!$B$1))='S'!$B$1</xm:f><xm:f>'S'!$B$1</xm:f><x14:dxf><fill><patternFill><bgColor rgb="FFFFFF00"/></patternFill></fill></x14:dxf></x14:cfRule>` +
		`<x14:cfRule type="endsWith" priority="17" operator="endsWith" id="{3}"><xm:f>x</xm:f><xm:f>Nowhere!$B$1</xm:f></x14:cfRule><xm:sqref>A1:A2</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>`
	doc, warnings := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: ws}}, styles, "", "", nil)))
	for _, w := range warnings {
		if w.Code == warn.ContentUnsupported {
			t.Errorf("warning %v", w)
		}
	}
	cf := doc.Sheets[0].Conditional
	if len(cf) != 3 {
		t.Fatalf("%d conditional formats, want 3", len(cf))
	}
	if r := cf[0].Ranges; len(r) != 2 || r[0] != (sheet.Range{LastRow: 3}) || r[1] != (sheet.Range{FirstColumn: 2, LastColumn: 2}) {
		t.Errorf("ranges %+v", r)
	}
	between, equal := cf[0].Rules[0], cf[0].Rules[1]
	if between.Kind != sheet.RuleCellIs || between.Operator != "between" || between.Priority != 2 || !between.StopIfTrue ||
		len(between.Values) != 2 || between.Values[0].Number != 1 || between.Values[1] != (sheet.Value{Kind: sheet.Text, Text: `x"y`}) {
		t.Errorf("between %+v", between)
	}
	if s := between.Style; s == nil || !s.Font.Bold || s.Font.Color != rgb(0xFF0000) || s.Fill.Color != rgb(0x92D050) || s.Format != "" {
		t.Errorf("first differential style %+v", between.Style)
	}
	if equal.Formula != "" || len(equal.Values) != 1 || equal.Values[0] != (sheet.Value{Kind: sheet.Text, Text: "ab"}) {
		t.Errorf("a reference to B1 reads %+v", equal)
	}
	if rel := cf[0].Rules[2]; rel.Formula != "A2" {
		t.Errorf("a relative reference over a range %+v", rel)
	}
	ext := cf[2].Rules
	if len(ext) != 2 || cf[2].Ranges[0] != (sheet.Range{LastRow: 1}) {
		t.Fatalf("extension rules %+v", cf[2])
	}
	if b := ext[0]; b.Kind != sheet.RuleText || b.Operator != "beginsWith" || b.Formula != "" || b.Values[0].Text != "ab" || b.Style == nil || b.Style.Fill.Color != rgb(0xFFFF00) {
		t.Errorf("extension rule %+v", b)
	}
	if e := ext[1]; e.Formula != "Nowhere!$B$1" {
		t.Errorf("a reference to no sheet %+v", e)
	}
	if equal.Style == nil || equal.Style.Format != "0.000" || equal.Style.Border[css.Bottom].Color != rgb(0x0000FF) || equal.Style.Font.Bold {
		t.Errorf("equal %+v %+v", equal, equal.Style)
	}
	rules := cf[1].Rules
	want := []struct {
		kind   sheet.RuleKind
		op     string
		values []float64
	}{
		{sheet.RuleText, "containsText", nil},
		{sheet.RuleTop, "", []float64{2}},
		{sheet.RuleBottom, "", []float64{2}},
		{sheet.RuleBelowAverage, "", nil},
		{sheet.RuleDuplicates, "", nil},
		{sheet.RuleBlanks, "", nil},
		{sheet.RuleExpression, "", nil},
		{sheet.RuleIconSet, "", nil},
		{sheet.RuleColorScale, "", []float64{1.5, 2}},
		{sheet.RuleColorScale, "", nil},
		{sheet.RuleDataBar, "", []float64{-1, 3}},
		{sheet.RuleDataBar, "", []float64{1, 10}},
	}
	if len(rules) != len(want) {
		t.Fatalf("%d rules, want %d", len(rules), len(want))
	}
	for i, w := range want {
		r := rules[i]
		if r.Kind != w.kind || r.Operator != w.op || r.Priority != i+3 {
			t.Errorf("rule %d: %+v, want kind %v %q", i, r, w.kind, w.op)
			continue
		}
		if w.values == nil {
			continue
		}
		if len(r.Values) != len(w.values) {
			t.Errorf("rule %d: values %+v, want %v", i, r.Values, w.values)
			continue
		}
		for k, v := range w.values {
			if r.Values[k].Kind != sheet.Number || r.Values[k].Number != v {
				t.Errorf("rule %d: values %+v, want %v", i, r.Values, w.values)
			}
		}
	}
	if rules[0].Values[0].Text != "ab" || rules[6].Formula != "MOD(ROW(),2)=0" {
		t.Errorf("text %+v, expression %+v", rules[0], rules[6])
	}
	// A threshold formula is left for the builder.
	if v := rules[9].Values; len(v) != 2 || v[1] != (sheet.Value{Kind: sheet.Text, Text: "=$A$1*2"}) {
		t.Errorf("formula threshold %+v", v)
	}
	if s := rules[8].Scale; len(s) != 2 || s[0] != rgb(0xFF0000) || s[1] != rgb(0x0000FF) {
		t.Errorf("scale %+v", s)
	}
	if rules[10].Bar != rgb(0x638EC6) {
		t.Errorf("bar %+v", rules[10].Bar)
	}
	// The extended bar's axis is automatic, the plain one's none; both
	// keep the dataBar element's 10 and 90 percent lengths.
	if b := rules[10]; b.BarAxis != sheet.BarAxisAuto || b.BarMinLength != 0.1 || b.BarMaxLength != 0.9 || b.BarSolid {
		t.Errorf("extended bar %+v", b)
	}
	if b := rules[11]; b.BarAxis != sheet.BarAxisNone || b.BarMinLength != 0.1 || b.BarMaxLength != 0.9 {
		t.Errorf("plain bar %+v", b)
	}
	// showValue="0" hides the value (ECMA-376 Part 1, 18.3.1.28).
	if rules[10].BarOnly || !rules[11].BarOnly {
		t.Errorf("bars only %v and %v, want false and true", rules[10].BarOnly, rules[11].BarOnly)
	}
}

// TestRead_ErrorAndDeviationRules reads the error rules, an aboveAverage
// rule's standard deviations, capped, and a time period rule (ECMA-376
// Part 1, 18.18.12 ST_CfType containsErrors, notContainsErrors and
// timePeriod, 18.3.1.10 stdDev and timePeriod).
func TestRead_ErrorAndDeviationRules(t *testing.T) {
	ws := `<sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData>` +
		`<conditionalFormatting sqref="A1:A4"><cfRule type="containsErrors" priority="1"><formula>ISERROR(A1)</formula></cfRule>` +
		`<cfRule type="notContainsErrors" priority="2"><formula>NOT(ISERROR(A1))</formula></cfRule>` +
		`<cfRule type="aboveAverage" priority="3" stdDev="2"/><cfRule type="aboveAverage" priority="4" aboveAverage="0" stdDev="4000000000"/>` +
		`<cfRule type="timePeriod" priority="5" timePeriod="last7Days"><formula>AND(TODAY()-FLOOR(A1,1)&lt;=6,FLOOR(A1,1)&lt;=TODAY())</formula></cfRule></conditionalFormatting>`
	doc, _ := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: ws}}, "", "", "", nil)))
	rules := doc.Sheets[0].Conditional[0].Rules
	if len(rules) != 5 {
		t.Fatalf("%d rules, want 5", len(rules))
	}
	if r := rules[4]; r.Kind != sheet.RuleTimePeriod || r.Operator != "last7Days" || r.Formula != "" {
		t.Errorf("time period %+v", r)
	}
	if rules[0].Kind != sheet.RuleErrors || rules[1].Kind != sheet.RuleNoErrors {
		t.Errorf("error rules %v, %v", rules[0].Kind, rules[1].Kind)
	}
	if r := rules[2]; r.Kind != sheet.RuleAboveAverage || len(r.Values) != 1 || r.Values[0].Number != 2 {
		t.Errorf("two deviations above %+v", r)
	}
	if r := rules[3]; r.Kind != sheet.RuleBelowAverage || len(r.Values) != 1 || r.Values[0].Number != maxStdDev {
		t.Errorf("deviations below, capped %+v", r)
	}
}

// TestRead_DataBarExtension reads what Excel draws of a data bar's Excel
// 2010 extension (MS-XLSX, 2.6.29 x14:dataBar): its lengths over the
// dataBar element's, its outline colours, its axis colour and direction.
func TestRead_DataBarExtension(t *testing.T) {
	ws := `<sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData>` +
		`<conditionalFormatting sqref="A1:A4"><cfRule type="dataBar" priority="1"><dataBar><cfvo type="min"/><cfvo type="max"/><color rgb="FF638EC6"/></dataBar>` +
		`<extLst><ext uri="{B025F937-C7B1-47D3-B67F-A62EFF666E3E}" xmlns:x14="` + nsX14 + `"><x14:id>{1}</x14:id></ext></extLst></cfRule>` +
		`<cfRule type="dataBar" priority="2"><dataBar><cfvo type="min"/><cfvo type="max"/><color rgb="FF63C384"/></dataBar>` +
		`<extLst><ext uri="{B025F937-C7B1-47D3-B67F-A62EFF666E3E}" xmlns:x14="` + nsX14 + `"><x14:id>{2}</x14:id></ext></extLst></cfRule></conditionalFormatting>` +
		`<extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}" xmlns:x14="` + nsX14 + `"><x14:conditionalFormattings><x14:conditionalFormatting xmlns:xm="` + nsXM + `">` +
		`<x14:cfRule type="dataBar" id="{1}"><x14:dataBar minLength="0" maxLength="100" border="1" direction="rightToLeft" negativeBarBorderColorSameAsPositive="0">` +
		`<x14:cfvo type="autoMin"/><x14:cfvo type="autoMax"/><x14:borderColor rgb="FF00FF00"/><x14:negativeFillColor rgb="FFFF0000"/><x14:negativeBorderColor rgb="FF0000FF"/><x14:axisColor rgb="FF000080"/></x14:dataBar></x14:cfRule>` +
		`<x14:cfRule type="dataBar" id="{2}"><x14:dataBar border="1"><x14:cfvo type="autoMin"/><x14:cfvo type="autoMax"/></x14:dataBar></x14:cfRule>` +
		`<xm:sqref>A1:A4</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>`
	doc, _ := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: ws}}, "", "", "", nil)))
	rules := doc.Sheets[0].Conditional[0].Rules
	if len(rules) != 2 {
		t.Fatalf("%d rules, want 2", len(rules))
	}
	r := rules[0]
	if r.BarMinLength != 0 || r.BarMaxLength != 1 || !r.BarRightToLeft || r.BarBorder != rgb(0x00FF00) || r.BarNegativeBorder != rgb(0x0000FF) || r.BarAxisColor != rgb(0x000080) {
		t.Errorf("first extension %+v", r)
	}
	r = rules[1]
	if r.BarMinLength != 0.1 || r.BarMaxLength != 0.9 || r.BarRightToLeft || r.BarBorder != rgb(0x63C384) || r.BarNegativeBorder != r.BarBorder {
		t.Errorf("second extension, the defaults %+v", r)
	}
}

// TestRead_IconSets locks the reading of an icon set rule and of its
// Excel 2010 extension: the set, the thresholds over the range, the gte
// flags, reverse, showValue and the custom icons.
func TestRead_IconSets(t *testing.T) {
	t.Parallel()
	ws := `<sheetData><row r="1"><c r="A1"><v>1</v></c></row><row r="2"><c r="A2"><v>5</v></c></row></sheetData>` +
		`<conditionalFormatting sqref="A1:A2"><cfRule type="iconSet" priority="1"><iconSet iconSet="4Rating" reverse="1" showValue="0">` +
		`<cfvo type="percent" val="0"/><cfvo type="percent" val="25"/><cfvo type="num" val="3" gte="0"/><cfvo type="max"/></iconSet></cfRule></conditionalFormatting>` +
		`<extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}" xmlns:x14="` + nsX14 + `"><x14:conditionalFormattings><x14:conditionalFormatting xmlns:xm="` + nsXM + `">` +
		`<x14:cfRule type="iconSet" priority="2" id="{9}"><x14:iconSet iconSet="3Stars" custom="1"><x14:cfvo type="percent"><xm:f>0</xm:f></x14:cfvo>` +
		`<x14:cfvo type="percent"><xm:f>33</xm:f></x14:cfvo><x14:cfvo type="percent"><xm:f>67</xm:f></x14:cfvo>` +
		`<x14:cfIcon iconSet="3Flags" iconId="2"/><x14:cfIcon iconSet="NoIcons" iconId="0"/><x14:cfIcon iconSet="3Stars" iconId="2"/></x14:iconSet></x14:cfRule>` +
		`<xm:sqref>A1:A2</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>`
	doc, _ := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: ws}}, minimalStyles, "", "", nil)))
	cf := doc.Sheets[0].Conditional
	if len(cf) != 2 {
		t.Fatalf("%d conditional formats, want 2", len(cf))
	}
	r := cf[0].Rules[0]
	want := []float64{1, 2, 3, 5}
	if r.Kind != sheet.RuleIconSet || r.Icons != "4Rating" || !r.IconsReversed || !r.IconsOnly || len(r.Values) != 4 || len(r.IconsAbove) != 4 || !r.IconsAbove[2] || r.IconsAbove[1] {
		t.Fatalf("icon set %+v", r)
	}
	for i, v := range want {
		if r.Values[i].Number != v {
			t.Errorf("threshold %d = %v, want %v", i, r.Values[i], v)
		}
	}
	x := cf[1].Rules[0]
	if x.Icons != "3Stars" || len(x.Values) != 3 || len(x.IconsCustom) != 3 || x.IconsCustom[0] != "3Flags:2" || x.IconsCustom[1] != "NoIcons:0" {
		t.Errorf("extended icon set %+v", x)
	}
}

// TestRead_ScalesOverNoNumber leaves out a colour scale, a data bar and
// an icon set whose thresholds need the numbers of a range that holds
// none, as Office 2007 templates write them over empty tables: they
// paint numbers alone, and nothing is reported.
func TestRead_ScalesOverNoNumber(t *testing.T) {
	t.Parallel()
	ws := `<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>a</t></is></c></row></sheetData>` +
		`<conditionalFormatting sqref="A1:A9"><cfRule type="colorScale" priority="1"><formula>MAX(IF(ISBLANK($A$1:$A$9), "", $A$1:$A$9))</formula>` +
		`<colorScale><cfvo type="min" val="0"/><cfvo type="percent" val="50"/><cfvo type="max" val="0"/><color rgb="FFF8696B"/><color rgb="FFFFEB84"/><color rgb="FF63BE7B"/></colorScale></cfRule>` +
		`<cfRule type="dataBar" priority="2"><dataBar><cfvo type="min" val="0"/><cfvo type="max" val="0"/><color rgb="FF638EC6"/></dataBar></cfRule>` +
		`<cfRule type="iconSet" priority="3"><iconSet><cfvo type="percentile" val="0"/><cfvo type="percentile" val="33"/><cfvo type="percentile" val="67"/></iconSet></cfRule>` +
		`<cfRule type="top10" dxfId="0" priority="4" rank="10"/></conditionalFormatting>`
	doc, _ := readBytes(t, oneSheet(t, ws))
	cf := doc.Sheets[0].Conditional
	if len(cf) != 1 || len(cf[0].Rules) != 1 || cf[0].Rules[0].Kind != sheet.RuleTop {
		t.Errorf("conditional formats %+v, want the top 10 rule alone", cf)
	}
}
