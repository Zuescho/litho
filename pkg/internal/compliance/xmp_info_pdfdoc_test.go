package compliance

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestXMPInfoText_ReadsTheUpperUndefinedBytesAsVeraPDF pins the two bytes of
// the upper half that Latin-1 and PDFDocEncoding disagree on, measured on
// veraPDF 1.30.0 with crafted PDF/A-1b files: an Info /Title "co<9F>op"
// equals no dc:title, the soft hyphen in "co" 0xAD "op" equals a dc:title
// holding U+00AD.
func TestXMPInfoText_ReadsTheUpperUndefinedBytesAsVeraPDF(t *testing.T) {
	if _, control := XMPInfoText(ast.PdfString("co\x9fop")); !control {
		t.Error("an Info string holding 0x9F was found comparable with an XMP value")
	}
	text, control := XMPInfoText(ast.PdfString("co\xadop"))
	if control || text != "co­op" {
		t.Errorf("XMPInfoText(co<AD>op) = %q, %v, want %q, false", text, control, "co­op")
	}
}
