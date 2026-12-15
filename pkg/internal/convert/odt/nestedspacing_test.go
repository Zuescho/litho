package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_NestedListSpacedOnce spaces the paragraphs of a nested list
// as the same paragraphs side by side: the leading taken off a
// paragraph's top padding is taken once, however deep the list.
func TestConvert_NestedListSpacedOnce(t *testing.T) {
	auto := `<style:style style:name="S" style:family="paragraph"><style:paragraph-properties style:line-spacing="0.2cm" fo:padding-top="1cm"/></style:style>`
	p := `<text:p text:style-name="S">a</text:p>`
	gap := func(body string) float64 {
		t.Helper()
		ls := lines(convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0])
		if len(ls) < 2 {
			t.Fatalf("lines = %+v", ls)
		}
		return ls[len(ls)-1].y - ls[len(ls)-2].y
	}
	flat := gap(p + p)
	nested := p
	for range 4 {
		nested = `<text:list><text:list-item>` + p + nested + `</text:list-item></text:list>`
	}
	if got := gap(nested); !near(got, flat, 0.3) {
		t.Errorf("gap of the innermost pair = %.2f, want %.2f as between two paragraphs side by side", got, flat)
	}
}

// TestConvert_PaddingAloneJoins joins two paragraphs of equal padding and
// no border as Writer does: the padding between them goes, and stays
// between two paragraphs of other side margins.
func TestConvert_PaddingAloneJoins(t *testing.T) {
	auto := `<style:style style:name="S" style:family="paragraph"><style:paragraph-properties style:line-spacing="0.2cm" fo:padding-top="1cm"/></style:style>` +
		`<style:style style:name="I" style:family="paragraph"><style:paragraph-properties style:line-spacing="0.2cm" fo:padding-top="1cm" fo:margin-left="1cm"/></style:style>` +
		`<style:style style:name="N" style:family="paragraph"><style:paragraph-properties style:line-spacing="0.2cm"/></style:style>`
	gap := func(first, second string) float64 {
		t.Helper()
		body := `<text:p text:style-name="` + first + `">a</text:p><text:p text:style-name="` + second + `">a</text:p>`
		ls := lines(convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0])
		if len(ls) != 2 {
			t.Fatalf("lines = %+v", ls)
		}
		return ls[1].y - ls[0].y
	}
	plain := gap("N", "N")
	if got := gap("S", "S"); !near(got, plain, 0.3) {
		t.Errorf("gap of two padded paragraphs of one box = %.2f, want %.2f as without padding", got, plain)
	}
	if got, want := gap("S", "I"), plain+28.35; !near(got, want, 0.3) {
		t.Errorf("gap of two padded paragraphs of other side margins = %.2f, want %.2f, the padding kept", got, want)
	}
}
