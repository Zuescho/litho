package ods

import (
	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// maxFieldButtons caps the field buttons of one band of a pivot chart.
// Anti-DoS guard, not spec-mandated: a pivot table has a field per
// column of its source, and past a few buttons a band runs off the
// chart's edge, where nothing of it prints.
const maxFieldButtons = 64

// The texts Calc writes on field buttons, in the English of the pinned
// image's LibreOffice: the data field's button, and what a page field
// shows after its name when it filters on no member, or on several.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/PivotChartRoundTrip.ods and tdf107097.ods
//     print "Data" on the button of the data field, over the legend.
//   - probe, ods: page fields print "Subdivision | - all -", "Subdivision
//     | Bigger" under table:selected-page="Bigger", and "Subdivision | -
//     multiple -" with a member hidden and none selected.
const (
	dataFieldLabel   = "Data"
	pageAllLabel     = "- all -"
	pageSeveralLabel = "- multiple -"
)

// pivotButtons sets the field buttons of each pivot chart r read, from the
// pivot table its source names among the table:data-pilot-table elements
// of pilots (ODF 1.3 Part 3, 9.6 Data Pilot Tables): a button for each
// page, row and column field in document order, labelled with the
// field's table:source-field-name, and the data field's button with its
// table:is-data-layout-field fields. A field with a member whose
// table:display is false filters, and draws its arrow blue; a page field
// shows its table:selected-page after its name. A chart whose source
// names no table of pilots keeps no buttons.
//
// # Corpus evidence
//
//   - probe, ods: PivotChartRoundTrip's row and page fields given a
//     tableooo:display-name print their source names on their buttons.
func (r *reader) pivotButtons(pilots *odf.Element) {
	for _, c := range r.pivots {
		for _, t := range pilots.All(odf.NSTable, "data-pilot-table") {
			if t.A(odf.NSTable, "name") == c.PivotSource {
				c.FieldButtons = fieldButtons(t)
				break
			}
		}
	}
}

// fieldButtons returns the field buttons of the pivot table t.
func fieldButtons(t *odf.Element) *chart.FieldButtons {
	fb := &chart.FieldButtons{}
	for _, f := range t.All(odf.NSTable, "data-pilot-field") {
		b := chart.FieldButton{Label: f.A(odf.NSTable, "source-field-name"), Filtered: hidesMembers(f)}
		if f.A(odf.NSTable, "is-data-layout-field") == "true" {
			b = chart.FieldButton{Label: dataFieldLabel, Data: true}
		}
		var band *[]chart.FieldButton
		switch f.A(odf.NSTable, "orientation") {
		case "page":
			band = &fb.Page
			shown := pageAllLabel
			switch sel := f.A(odf.NSTable, "selected-page"); {
			case sel != "":
				shown, b.Filtered = sel, true
			case b.Filtered:
				shown = pageSeveralLabel
			}
			b.Label += " | " + shown
		case "row":
			band = &fb.Row
		case "column":
			band = &fb.Legend
		default:
			continue
		}
		if len(*band) < maxFieldButtons {
			*band = append(*band, b)
		}
	}
	return fb
}

// hidesMembers reports a pivot field f that hides one of its members
// (ODF 1.3 Part 3, table:display false on a table:data-pilot-member).
func hidesMembers(f *odf.Element) bool {
	for _, l := range f.All(odf.NSTable, "data-pilot-level") {
		for _, m := range l.Child(odf.NSTable, "data-pilot-members").All(odf.NSTable, "data-pilot-member") {
			if m.A(odf.NSTable, "display") == "false" {
				return true
			}
		}
	}
	return false
}
