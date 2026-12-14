package odt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestConvert_TabsFromTheIndent counts a paragraph's tab stops from its
// indent once: the text after a tab to a left stop at 3 cm in a paragraph
// indented by 2 cm starts 5 cm from the page area's edge, as LibreOffice
// prints the same paragraph (probe through the pinned image).
func TestConvert_TabsFromTheIndent(t *testing.T) {
	auto := `<style:style style:name="M2" style:family="paragraph"><style:paragraph-properties fo:margin-left="2cm"><style:tab-stops><style:tab-stop style:position="3cm" style:type="left"/></style:tab-stops></style:paragraph-properties></style:style>`
	res := convertDoc(t, doc{contentAuto: auto, body: `<text:p text:style-name="M2">ab<text:tab/>X</text:p>`}.pack(t), office.Options{})
	found := false
	for _, r := range runs(res.Pages[0]) {
		if r.text == "X" {
			found = true
			if !near(r.x, 198.43, 0.5) {
				t.Errorf("text after the tab at %.2f, want 198.43", r.x)
			}
		}
	}
	if !found {
		t.Fatal("X not drawn")
	}
}

// TestConvert_HangingTabToTheIndent takes the tab of a hanging first line
// to the paragraph's indent before its custom stops, as LibreOffice
// prints the same paragraph (probe through the pinned image).
func TestConvert_HangingTabToTheIndent(t *testing.T) {
	auto := `<style:style style:name="H" style:family="paragraph"><style:paragraph-properties fo:margin-left="2cm" fo:text-indent="-2cm"><style:tab-stops><style:tab-stop style:position="10cm" style:type="right"/></style:tab-stops></style:paragraph-properties></style:style>`
	res := convertDoc(t, doc{contentAuto: auto, body: `<text:p text:style-name="H">2)<text:tab/>X</text:p>`}.pack(t), office.Options{})
	found := false
	for _, r := range runs(res.Pages[0]) {
		if r.text == "X" {
			found = true
			if !near(r.x, 113.39, 0.5) {
				t.Errorf("text after the tab at %.2f, want 113.39", r.x)
			}
		}
	}
	if !found {
		t.Fatal("X not drawn")
	}
}

// TestConvert_StopPastTheLineEnd ends the text after a right, a centred
// and a decimal tab stop that lies past the paragraph's end at that end,
// on the tab's line, as LibreOffice prints the same paragraphs (probe
// through the pinned image: "12.5" after a stop at 16 cm of a paragraph
// ending at 11 cm ends at 396.95 points, the page's margin 56.8).
func TestConvert_StopPastTheLineEnd(t *testing.T) {
	var auto, body string
	for _, kind := range []string{`right"`, `center"`, `char" style:char="."`} {
		name := "S" + kind[:1]
		auto += `<style:style style:name="` + name + `" style:family="paragraph"><style:paragraph-properties fo:margin-right="5cm"><style:tab-stops><style:tab-stop style:position="16cm" style:type="` + kind + ` style:leader-style="dotted" style:leader-text="."/></style:tab-stops></style:paragraph-properties></style:style>`
		body += `<text:p text:style-name="` + name + `">Title<text:tab/>12.5</text:p>`
	}
	res := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
	ls := lines(res.Pages[0])
	if len(ls) != 3 {
		t.Fatalf("%d lines, want 3: %v", len(ls), ls)
	}
	end := (21 - 2 - 5) / 2.54 * 72
	n := 0
	for _, r := range runs(res.Pages[0]) {
		if r.text == "12.5" {
			n++
			if w := 21.0; !near(r.x+w, end, 0.2) {
				t.Errorf("12.5 ends at %.2f, want %.2f", r.x+w, end)
			}
		}
	}
	if n != 3 {
		t.Errorf("12.5 drawn %d times, want 3", n)
	}
}

// TestConvert_TabStopsPastTheCapReported reports the tab stops a paragraph
// leaves out past maxTabStops, once a conversion, and nothing at the cap.
func TestConvert_TabStopsPastTheCapReported(t *testing.T) {
	for n, want := range map[int]int{maxTabStops: 0, maxTabStops + 1: 1} {
		var stops strings.Builder
		for i := range n {
			fmt.Fprintf(&stops, `<style:tab-stop style:position="%dmm"/>`, i+1)
		}
		auto := `<style:style style:name="T" style:family="paragraph"><style:paragraph-properties><style:tab-stops>` + stops.String() + `</style:tab-stops></style:paragraph-properties></style:style>`
		res := convertDoc(t, doc{contentAuto: auto, body: `<text:p text:style-name="T">a<text:tab/>b</text:p><text:p text:style-name="T">c</text:p>`}.pack(t), office.Options{})
		got := 0
		for _, w := range res.Warnings {
			if w.Code == warn.LimitReached && w.Effect == warn.Omitted && strings.Contains(w.Message, "tab stops") {
				got++
			}
		}
		if got != want {
			t.Errorf("%d stops: %d tab stop warnings, want %d: %+v", n, got, want, res.Warnings)
		}
	}
}
