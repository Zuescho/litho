package docx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_ChargesSharedStylesAsTheyAreBuilt refuses a document of a
// distinct style a run while its tree is built, each style the document's
// table adopts charged as it is adopted, not once the layout holds it.
func TestConvert_ChargesSharedStylesAsTheyAreBuilt(t *testing.T) {
	var body strings.Builder
	for i := range 1_000 {
		body.WriteString(`<w:p>`)
		for j := range 20 {
			k := i*20 + j
			fmt.Fprintf(&body, `<w:r><w:rPr><w:color w:val="%06X"/></w:rPr><w:t xml:space="preserve">s%d </w:t></w:r>`, k, k)
		}
		body.WriteString(`</w:p>`)
	}
	data := docx(t, body.String(), nil)
	const budget = 64 << 20
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Convert(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("Convert: %v, want the budget's refusal", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 2*budget {
		t.Errorf("allocated %d MiB before the refusal", got>>20)
	}
}
