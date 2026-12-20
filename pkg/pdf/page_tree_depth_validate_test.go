package pdf

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// pageTreePDF returns a one-page document whose page sits depth nodes of
// pages below the root, painting in DeviceRGB with no output intent.
func pageTreePDF(depth int) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>"}
	for i := range depth {
		objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", 3+i))
	}
	objs = append(objs,
		fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 200 100] /Contents %d 0 R >>", 1+depth, 3+depth),
		"<< /Length 23 >>\nstream\n1 0 0 rg 0 0 50 50 re f\nendstream",
	)
	return buildPDF(objs)
}

// TestValidatePDFA_DeepPageTreeValidatedAsAShallowOne pins that validation
// walks the page tree as deep as the reader does: a page 150 nodes below the
// root fails the rules a page one node below it fails, and nothing is
// reported unchecked.
func TestValidatePDFA_DeepPageTreeValidatedAsAShallowOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rules := func(depth int) ([]string, []models.Unchecked) {
		t.Helper()
		data := pageTreePDF(depth)
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer r.Close()
		if n, err := r.PageCount(ctx); err != nil || n != 1 {
			t.Fatalf("depth %d: PageCount = %d, %v; want 1", depth, n, err)
		}
		var unchecked []models.Unchecked
		violations, err := r.ValidatePDFAReport(ctx, models.PDFA2b, WithUncheckedReport(&unchecked))
		if err != nil {
			t.Fatalf("depth %d: ValidatePDFAReport: %v", depth, err)
		}
		var out []string
		for _, v := range violations {
			out = append(out, fmt.Sprintf("%s t%d", v.Clause, v.TestNumber))
		}
		slices.Sort(out)
		return slices.Compact(out), unchecked
	}
	shallow, _ := rules(1)
	deep, unchecked := rules(150)
	if !slices.Contains(shallow, "6.2.4.3 t2") {
		t.Fatalf("shallow: rules %v, want the DeviceRGB fill without an output intent", shallow)
	}
	if !slices.Equal(deep, shallow) {
		t.Errorf("150 deep: rules %v, want those of the shallow tree %v", deep, shallow)
	}
	if len(unchecked) != 0 {
		t.Errorf("150 deep: unchecked %+v, want none", unchecked)
	}
}
