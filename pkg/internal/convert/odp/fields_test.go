package odp

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/models"
)

// TestImpressFormat locks the Impress field formats data styles choose,
// en-US's and de-DE's (see [reader.fieldCode], which holds the
// measurements).
func TestImpressFormat(t *testing.T) {
	const ns = `xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"`
	for _, tc := range []struct {
		xml, want, de string
	}{
		{`<number:date-style ` + ns + ` number:automatic-order="true"><number:day number:style="long"/><number:text>.</number:text><number:month number:style="long"/><number:text>.</number:text><number:year number:style="long"/></number:date-style>`, "mm/dd/yy", "DD.MM.YY"},
		{`<number:date-style ` + ns + `><number:day number:style="long"/><number:text>.</number:text><number:month number:style="long"/><number:text>.</number:text><number:year number:style="long"/></number:date-style>`, "mm/dd/yyyy", "DD.MM.YYYY"},
		{`<number:date-style ` + ns + `><number:day/><number:text>. </number:text><number:month number:textual="true"/><number:text> </number:text><number:year number:style="long"/></number:date-style>`, "mmm d, yyyy", "D. MMM YYYY"},
		{`<number:date-style ` + ns + `><number:day/><number:month number:style="long" number:textual="true"/><number:year number:style="long"/></number:date-style>`, "mmmm d, yyyy", "D. MMMM YYYY"},
		{`<number:date-style ` + ns + `><number:day-of-week number:style="long"/><number:day/><number:month number:style="long" number:textual="true"/><number:year number:style="long"/></number:date-style>`, "dddd, mmmm d, yyyy", `DDDD", "D. MMMM YYYY`},
		{`<number:time-style ` + ns + `><number:hours/><number:text>:</number:text><number:minutes/><number:text>:</number:text><number:seconds/><number:am-pm/></number:time-style>`, "hh:mm:ss AM/PM", "HH:MM:SS AM/PM"},
		{`<number:time-style ` + ns + `><number:hours/><number:text>:</number:text><number:minutes/></number:time-style>`, "hh:mm", "HH:MM"},
		{`<number:time-style ` + ns + `><number:hours/><number:minutes/><number:am-pm/></number:time-style>`, "hh:mm AM/PM", "HH:MM AM/PM"},
		{`<number:date-style ` + ns + `><number:year number:style="long"/><number:month/></number:date-style>`, "", ""},
		{`<number:date-style ` + ns + `><number:quarter/><number:day/><number:month/><number:year number:style="long"/></number:date-style>`, "", ""},
	} {
		el, err := odf.ParseXML(context.Background(), []byte(tc.xml))
		if err != nil {
			t.Fatal(err)
		}
		got, index, ok := impressFormat(el)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: %q %v, want %q", tc.xml, got, ok, tc.want)
		}
		if de := numfmt.Code(models.LocaleDeDE, index); ok && de != tc.de {
			t.Errorf("%s: de-DE %q, want %q", tc.xml, de, tc.de)
		}
	}
}
