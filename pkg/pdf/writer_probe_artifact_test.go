package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"
)

// onePageTextPDF is a Letter page drawing content in Helvetica.
func onePageTextPDF(content string) []byte {
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R " +
			"/Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	})
}

// TestProbeIntegrityCountsArtifactText pins that the remediation probe counts
// text marked as an artifact: it is still drawn, so a fix that marks it loses
// nothing.
func TestProbeIntegrityCountsArtifactText(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := onePageTextPDF("/Artifact <</Type /Pagination /Subtype /Footer>> BDC\n" +
		"BT /F1 9 Tf 300 30 Td (Page 1) Tj ET\nEMC\n")
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	snap, err := probeIntegrity(ctx, r, false)
	if err != nil {
		t.Fatalf("probeIntegrity: %v", err)
	}
	if snap.textLen == 0 {
		t.Error("probe counted no text on a page whose only text is a pagination artifact")
	}
}

// TestProbeIntegrityStructureTextLeavesPlainArtifacts pins the measure of the
// text a reader of the structure is given: a pagination artifact counts, as
// furniture a reader skips by design, and a plain artifact does not, since
// assistive technology never reads it.
func TestProbeIntegrityStructureTextLeavesPlainArtifacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := onePageTextPDF("/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Tagged) Tj ET EMC\n" +
		"/Artifact <</Type /Pagination /Subtype /Footer>> BDC BT /F1 9 Tf 300 30 Td (Page 1) Tj ET EMC\n" +
		"/Artifact BMC BT /F1 12 Tf 72 400 Td (Hidden body) Tj ET EMC\n")
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	snap, err := probeIntegrity(ctx, r, true)
	if err != nil {
		t.Fatalf("probeIntegrity: %v", err)
	}
	if len(snap.pageTree) != 1 || len(snap.pageText) != 1 {
		t.Fatalf("pageTree = %v, pageText = %v, want one page each", snap.pageTree, snap.pageText)
	}
	tagged, footer, hidden := len("Tagged"), len("Page 1"), len("Hidden body")
	if got := snap.pageTree[0]; got < tagged+footer || got >= tagged+footer+hidden {
		t.Errorf("structure text = %d characters, want the tagged text and the footer, %d or so, without the plain artifact", got, tagged+footer)
	}
	if got := snap.pageText[0]; got < tagged+footer+hidden {
		t.Errorf("text = %d characters, want every artifact counted, at least %d", got, tagged+footer+hidden)
	}
}
