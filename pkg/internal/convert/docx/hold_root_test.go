package docx

import (
	"bytes"
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReleaseRoot_LeavesTheBodyGarbage pins that the main part's tree is
// garbage once [document.releaseRoot] gives its charge back: no element
// of it outlives the build but the VML shape types the headers may name,
// which the release keeps charged. The body holds what the build keeps
// tables of elements for: a text frame, fitted text, a VML shape and its
// type, tracked changes, line numbering, a heading and a table of
// contents to update.
func TestReleaseRoot_LeavesTheBodyGarbage(t *testing.T) {
	const shapetype = `<v:shapetype id="_x0000_t202" coordsize="21600,21600" o:spt="202" path="m,l,21600r21600,l21600,xe"/>`
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>old</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>Heading</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:framePr w:w="851" w:h="1701" w:hRule="exact" w:wrap="around" w:hAnchor="margin" w:x="7939" w:y="3403"/></w:pPr><w:r><w:t>Frame</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:fitText w:val="2880" w:id="3"/></w:rPr><w:t>fitted</w:t></w:r></w:p>` +
		`<w:p><w:r><w:pict>` + shapetype + `<v:shape type="#_x0000_t202" style="width:60pt;height:30pt"/></w:pict></w:r></w:p>` +
		`<w:p><w:del w:id="1" w:author="a"><w:r><w:delText>gone</w:delText></w:r></w:del><w:ins w:id="2" w:author="a"><w:r><w:t>kept</w:t></w:r></w:ins></w:p>` +
		`<w:sectPr><w:pgMar w:top="1440" w:left="1440" w:bottom="1440" w:right="1440"/><w:lnNumType w:countBy="2" w:start="10"/></w:sectPr>`
	for name, opts := range map[string]office.Options{
		"plain":       {},
		"options":     {UpdateIndexes: true, TrackedChanges: models.TrackedChangesMarked, DerivedAltText: true, Comments: models.CommentsMargin},
		"single page": {SinglePage: true, TrackedChanges: models.TrackedChangesMarked},
	} {
		t.Run(name, func(t *testing.T) {
			var total, freed, kept atomic.Int64
			var survivors int64 = -1
			rootReleased = func(root *ooxml.Element) func() {
				var walk func(e *ooxml.Element, typ bool)
				walk = func(e *ooxml.Element, typ bool) {
					typ = typ || e.Local == "shapetype"
					if typ {
						kept.Add(1)
					}
					total.Add(1)
					runtime.AddCleanup(e, func(int) { freed.Add(1) }, 0)
					for _, k := range e.Children {
						walk(k, typ)
					}
				}
				walk(root, false)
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
			defer func() { rootReleased = nil }()
			if _, err := Convert(context.Background(), bytes.NewReader(docx(t, body, nil)), testFonts(t), opts); err != nil {
				t.Fatal(err)
			}
			if survivors < 0 {
				t.Fatal("the main part's tree was not released")
			}
			if survivors > kept.Load() {
				t.Errorf("%d of the tree's %d elements outlive its release, past the %d of the shape types it keeps", survivors, total.Load(), kept.Load())
			}
		})
	}
}
