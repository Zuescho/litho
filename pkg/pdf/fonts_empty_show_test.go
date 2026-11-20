package pdf

import (
	"context"
	"os"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/plugins"
)

// TestFontEmbedKerningOnlyTJ remediates testdata/remediate/kerning_only_tj.pdf,
// a synthetic document whose /F2 (Helvetica) is selected only by a kerning-only
// TJ array ([-1112]TJ) painting zero character bytes. Both /F1 and /F2 must be
// embedded so the PDF/A-2b output validates with zero residual violations.
func TestFontEmbedKerningOnlyTJ(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/remediate/kerning_only_tj.pdf")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	sans, err := os.ReadFile("testdata/fonts/example_sans.ttf")
	if err != nil {
		t.Fatalf("reading font program: %v", err)
	}
	serif := fontbuild.TrueType{
		PostScriptName: "FixtureSerif", Family: "Fixture Serif", Subfamily: "Regular", NotdefAdvance: 500,
		Glyphs: []fontbuild.Glyph{
			{Name: "H", Unicode: 'H', Advance: 722},
			{Name: "e", Unicode: 'e', Advance: 444},
			{Name: "l", Unicode: 'l', Advance: 278},
			{Name: "o", Unicode: 'o', Advance: 500},
		},
	}.Build()
	provider := plugins.FontProviderFunc(func(_ context.Context, req models.FontRequest) ([]byte, error) {
		switch req.BaseFont {
		case "Times-Roman":
			return serif, nil
		case "Helvetica":
			return sans, nil
		}
		return nil, nil
	})

	_, _, without := remediatedFixture(t, data)
	if without["6.2.11.4.1/1"] != 2 {
		t.Fatalf("precondition: without programs 6.2.11.4.1/1 = %d, want 2", without["6.2.11.4.1/1"])
	}

	report, _, with := remediatedFixture(t, data, WithFontProvider(provider))
	if len(report.FontRefusals) != 0 {
		t.Errorf("refusals %v, want none", report.FontRefusals)
	}
	if len(report.Residual) != 0 {
		t.Errorf("residual %v, want none", report.Residual)
	}
	if len(with) != 0 {
		t.Errorf("output violations %v, want none", with)
	}
}
