package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/schematron"
	"github.com/gotenberg/litho/pkg/models"
)

// facturXUnchecked validates data as Factur-X under lim through each of the
// four entry points that take [WithUncheckedReport], checks the report
// changes nothing else, and returns what each reported unchecked.
func facturXUnchecked(t *testing.T, data []byte, lim models.Limits) map[string][]models.Unchecked {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithLimits(lim))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	runs := map[string]func(opts ...ValidateOption) (string, error){
		"ValidateFacturX": func(opts ...ValidateOption) (string, error) {
			v, err := r.ValidateFacturX(ctx, opts...)
			return fmt.Sprint(v), err
		},
		"ValidateFacturXReport": func(opts ...ValidateOption) (string, error) {
			v, err := r.ValidateFacturXReport(ctx, opts...)
			return fmt.Sprint(v.Violations, v.Advisories), err
		},
		"ValidateZUGFeRD": func(opts ...ValidateOption) (string, error) {
			v, err := r.ValidateZUGFeRD(ctx, models.ZUGFeRD21, opts...)
			return fmt.Sprint(v), err
		},
		"ValidateZUGFeRDReport": func(opts ...ValidateOption) (string, error) {
			v, err := r.ValidateZUGFeRDReport(ctx, models.ZUGFeRD21, opts...)
			return fmt.Sprint(v.Violations, v.Advisories), err
		},
	}
	out := make(map[string][]models.Unchecked, len(runs))
	for name, run := range runs {
		plain, err := run()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var unchecked []models.Unchecked
		reported, err := run(WithUncheckedReport(&unchecked))
		if err != nil {
			t.Fatalf("%s with the report: %v", name, err)
		}
		if plain != reported {
			t.Errorf("%s: the report moved the result:\n%s\nagainst\n%s", name, reported, plain)
		}
		out[name] = unchecked
	}
	return out
}

// TestWithUncheckedReport_FacturXInvoicePastTheStreamBudget pins that a
// Factur-X validation reports an invoice XML past MaxStreamBytes as not
// checked against the XML schema and the Schematron rules, through each of
// its four entry points, and that an invoice within every limit reports
// nothing.
func TestWithUncheckedReport_FacturXInvoicePastTheStreamBudget(t *testing.T) {
	t.Parallel()
	invoice := compliantInvoiceXML(t)
	_, data := remediateFacturXBytes(t, writerTestPDF(), &models.FacturXConfig{InvoiceXML: invoice, Level: models.FacturXEN16931})

	budget := int64(len(invoice) - 1)
	want := []string{
		fmt.Sprintf("invoice XML past MaxStreamBytes (%d bytes) not checked against the CII XML schema", budget),
		fmt.Sprintf("invoice XML past MaxStreamBytes (%d bytes) not checked against the Schematron rules", budget),
	}
	for name, unchecked := range facturXUnchecked(t, data, models.Limits{MaxStreamBytes: budget}) {
		for _, w := range want {
			found := false
			for _, u := range unchecked {
				found = found || (u.What == w && u.Count > 0)
			}
			if !found {
				got, _ := json.Marshal(unchecked)
				t.Errorf("%s: unchecked %s, want %q", name, got, w)
			}
		}
	}
	for name, unchecked := range facturXUnchecked(t, data, models.Limits{}) {
		if unchecked == nil || len(unchecked) != 0 {
			t.Errorf("%s within every limit: unchecked %#v, want an empty list", name, unchecked)
		}
	}
}

// TestWithUncheckedReport_FacturXInvoiceNestedTooDeep pins that a Factur-X
// validation reports an invoice whose elements nest past
// [schematron.MaxPayloadDepth] as not checked against the Schematron rules.
func TestWithUncheckedReport_FacturXInvoiceNestedTooDeep(t *testing.T) {
	t.Parallel()
	const tag = "ram:IncludedNote"
	deep := strings.Replace(string(compliantInvoiceXML(t)), "</rsm:ExchangedDocument>",
		strings.Repeat("<"+tag+">", schematron.MaxPayloadDepth)+strings.Repeat("</"+tag+">", schematron.MaxPayloadDepth)+"</rsm:ExchangedDocument>", 1)
	_, data := remediateFacturXBytes(t, writerTestPDF(), &models.FacturXConfig{InvoiceXML: []byte(deep), Level: models.FacturXEN16931})

	want := fmt.Sprintf("invoice XML nested deeper than %d elements not checked against the Schematron rules", schematron.MaxPayloadDepth)
	for name, unchecked := range facturXUnchecked(t, data, models.Limits{}) {
		if len(unchecked) != 1 || unchecked[0].What != want {
			got, _ := json.Marshal(unchecked)
			t.Errorf("%s: unchecked %s, want %q", name, got, want)
		}
	}
}
