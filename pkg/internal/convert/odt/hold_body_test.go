package odt

import (
	"bytes"
	"context"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReleaseBody_LeavesTheBodyGarbage pins that the body's children the
// release drops are garbage once dropped, whatever the builder's tables
// kept of them: the comments printed in the margin, the anchor of a linked
// drawing, the cells of a table formula. It counts the dropped elements
// still alive after collections.
func TestReleaseBody_LeavesTheBodyGarbage(t *testing.T) {
	body := `<office:forms xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"><form:form form:name="F"/></office:forms>` +
		`<text:user-field-decls><text:user-field-decl text:name="u" office:value-type="float" office:value="2"/></text:user-field-decls>` +
		`<text:h text:outline-level="1">Heading</text:h>` +
		`<text:p>Commented<office:annotation office:name="c1"><dc:creator>A</dc:creator><text:p>note</text:p></office:annotation> text<office:annotation-end office:name="c1"/></text:p>` +
		`<text:p><draw:a xlink:type="simple" xlink:href="https://example.com" text:anchor-type="paragraph"><draw:frame svg:width="2cm" svg:height="1cm"><draw:text-box><text:p>box</text:p></draw:text-box></draw:frame></draw:a>linked</text:p>` +
		`<table:table table:name="T1"><table:table-column table:number-columns-repeated="2"/><table:table-row>` +
		`<table:table-cell office:value-type="float" office:value="3"><text:p>3</text:p></table:table-cell>` +
		`<table:table-cell table:formula="of:=[.A1]*2" office:value-type="float" office:value="6"><text:p>6</text:p></table:table-cell>` +
		`</table:table-row></table:table>`
	d := doc{body: body}
	for name, opts := range map[string]office.Options{
		"plain":       {},
		"options":     {UpdateIndexes: true, TrackedChanges: models.TrackedChangesMarked, DerivedAltText: true, FormFields: true, Comments: models.CommentsMargin},
		"annotations": {Comments: models.CommentsAnnotations},
		"single page": {SinglePage: true},
	} {
		t.Run(name, func(t *testing.T) {
			var total, freed atomic.Int64
			var survivors int64 = -1
			var kept []string
			bodyReleased = func(dropped *odf.Element) func() {
				for _, k := range dropped.Children {
					if keptInBody(k) {
						kept = append(kept, k.Name.Local)
					}
				}
				stack := slices.Clone(dropped.Children)
				for len(stack) > 0 {
					e := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					total.Add(1)
					runtime.AddCleanup(e, func(int) { freed.Add(1) }, 0)
					stack = append(stack, e.Children...)
				}
				return func() {
					// A cleanup runs on its own goroutine after the
					// collection that frees its element.
					for range 8 {
						runtime.GC()
						time.Sleep(2 * time.Millisecond)
					}
					survivors = total.Load() - freed.Load()
				}
			}
			defer func() { bodyReleased = nil }()
			if _, err := Convert(context.Background(), bytes.NewReader(d.flat()), fixtureFonts(t), opts); err != nil {
				t.Fatal(err)
			}
			if survivors < 0 {
				t.Fatal("the body was not released")
			}
			if survivors > 0 {
				t.Errorf("%d of the %d dropped elements outlive the release", survivors, total.Load())
			}
			if len(kept) > 0 {
				t.Errorf("the release drops %v, which a header may read", kept)
			}
		})
	}
}

// TestReleaseBody_KeepsTheBodyThePagesRead pins the documents whose body
// is read again while the pages are laid out, which keep it: a master
// page holding a table formula or an index, a body whose indexes are
// updated.
func TestReleaseBody_KeepsTheBodyThePagesRead(t *testing.T) {
	const layout = `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/></style:page-layout>`
	master := func(header string) string {
		return `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header>` + header + `</style:header></style:master-page>`
	}
	table := `<table:table table:name="T1"><table:table-column/><table:table-row><table:table-cell office:value-type="float" office:value="3"><text:p>3</text:p></table:table-cell></table:table-row></table:table>`
	for name, tc := range map[string]struct {
		d    doc
		opts office.Options
		kept bool
	}{
		"plain": {d: doc{body: `<text:p>Body</text:p>` + table}},
		"header formula": {d: doc{autoStyles: layout, body: `<text:p>Body</text:p>` + table, masters: master(
			`<table:table table:name="H"><table:table-column/><table:table-row><table:table-cell table:formula="of:=&lt;T1.A1&gt;" office:value-type="float" office:value="3"><text:p>3</text:p></table:table-cell></table:table-row></table:table>`)}, kept: true},
		"header index": {d: doc{autoStyles: layout, body: `<text:p>Body</text:p>`, masters: master(
			`<text:alphabetical-index text:name="I"><text:alphabetical-index-source/><text:index-body><text:p>entry</text:p></text:index-body></text:alphabetical-index>`)}, kept: true},
		"updated contents": {d: doc{body: `<text:table-of-content text:name="C"><text:table-of-content-source text:outline-level="1"/><text:index-body><text:p>old</text:p></text:index-body></text:table-of-content><text:h text:outline-level="1">Heading</text:h>`},
			opts: office.Options{UpdateIndexes: true}, kept: true},
		"stored contents": {d: doc{body: `<text:table-of-content text:name="C"><text:table-of-content-source text:outline-level="1"/><text:index-body><text:p>old</text:p></text:index-body></text:table-of-content><text:h text:outline-level="1">Heading</text:h>`}},
	} {
		t.Run(name, func(t *testing.T) {
			released := false
			bodyReleased = func(*odf.Element) func() {
				released = true
				return nil
			}
			defer func() { bodyReleased = nil }()
			if _, err := Convert(context.Background(), bytes.NewReader(tc.d.flat()), fixtureFonts(t), tc.opts); err != nil {
				t.Fatal(err)
			}
			if released == tc.kept {
				t.Errorf("released %v, want %v", released, !tc.kept)
			}
		})
	}
}
