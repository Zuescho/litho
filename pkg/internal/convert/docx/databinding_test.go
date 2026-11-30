package docx

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// boundPackage returns a DOCX package of body with one custom XML data
// store of item ID {11111111-2222-3333-4444-555555555555} holding store.
func boundPackage(t testing.TB, body, store string) []byte {
	t.Helper()
	files := pkgFiles(body, nil)
	files["customXml/item1.xml"] = store
	files["customXml/itemProps1.xml"] = `<ds:datastoreItem ds:itemID="{11111111-2222-3333-4444-555555555555}" xmlns:ds="http://schemas.openxmlformats.org/officeDocument/2006/customXml"/>`
	files["customXml/_rels/item1.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/customXmlProps" Target="itemProps1.xml"/></Relationships>`
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdcx" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/customXml" Target="../customXml/item1.xml"/></Relationships>`, 1)
	return zipFiles(t, files)
}

// boundControl returns a paragraph holding a content control of kind
// bound to xpath in the store storeID, its cached text cached.
func boundControl(kind, mappings, xpath, storeID, cached string) string {
	return `<w:p><w:sdt><w:sdtPr>` + kind + `<w:dataBinding w:prefixMappings="` + mappings + `" w:xpath="` + xpath + `" w:storeItemID="` + storeID + `"/></w:sdtPr>` +
		`<w:sdtContent><w:r><w:rPr><w:b/></w:rPr><w:t>` + cached + `</w:t></w:r></w:sdtContent></w:sdt></w:p>`
}

// TestDataBinding_ShowsTheStore prints a bound content control's value
// from its data store over its cached text (17.5.2.6 dataBinding): the
// path forms Word and template tools write, an attribute step, a step
// without an index (its first match), a drop-down list's display text
// for the stored value; and keeps the cached text of a date control, of
// an index past the last match, of an unknown prefix, of a predicate it
// does not read, of a store the document lacks.
func TestDataBinding_ShowsTheStore(t *testing.T) {
	t.Parallel()
	const store = `<inv xmlns="urn:test" xmlns:f="urn:fields"><customer id="c7">Northwind</customer><customer>Second</customer><status>p</status><when>2026-02-01</when>` +
		`<f:record><f:field ref="other" text="no"/><f:field ref="subject" text="ABC"/></f:record></inv>`
	const id = "{11111111-2222-3333-4444-555555555555}"
	const ns0 = "xmlns:ns0='urn:test'"
	tests := []struct {
		name, kind, mappings, xpath, storeID, want string
	}{
		{"word path", `<w:text/>`, ns0, "/ns0:inv[1]/ns0:customer[1]", strings.ToLower(id), "Northwind"},
		{"name predicates", `<w:text/>`, "xmlns:f='urn:other'", "/*[name()='ns0:inv']/*[name()='f:record']/*[name()='f:field' and @ref='subject']/@text", id, "ABC"},
		{"attribute step", `<w:text/>`, ns0, "/ns0:inv[1]/ns0:customer[1]/@id", id, "c7"},
		{"no index", `<w:text/>`, ns0, "/ns0:inv/ns0:customer", id, "Northwind"},
		{"second", `<w:text/>`, ns0, "/ns0:inv[1]/ns0:customer[2]", id, "Second"},
		{"drop-down", `<w:dropDownList><w:listItem w:displayText="Paid" w:value="p"/></w:dropDownList>`, ns0, "/ns0:inv[1]/ns0:status[1]", id, "Paid"},
		{"date", `<w:date><w:dateFormat w:val="d MMMM yyyy"/></w:date>`, ns0, "/ns0:inv[1]/ns0:when[1]", id, "cached"},
		{"index past the last", `<w:text/>`, ns0, "/ns0:inv[1]/ns0:customer[3]", id, "cached"},
		{"unknown prefix", `<w:text/>`, ns0, "/ns1:inv[1]/ns0:customer[1]", id, "cached"},
		{"predicate not read", `<w:text/>`, ns0, "/ns0:inv[1]/ns0:customer[last()]", id, "cached"},
		{"nested predicate", `<w:text/>`, ns0, "/ns0:inv[count(/ns0:inv[count(/ns0:inv)>0])>0]/ns0:customer[1]", id, "cached"},
		{"descendant", `<w:text/>`, ns0, "//ns0:customer", id, "cached"},
		{"no store", `<w:text/>`, ns0, "/ns0:inv[1]/ns0:customer[1]", "{99999999-2222-3333-4444-555555555555}", "cached"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := boundControl(tt.kind, tt.mappings, tt.xpath, tt.storeID, "cached")
			got := docText(convertBytes(t, boundPackage(t, body, store), office.Options{}))
			if strings.TrimSpace(got) != tt.want {
				t.Errorf("text %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDataBinding_DeepStore reads a node at the bottom of a store as deep
// as the package's parser takes, and its text gathered from below.
func TestDataBinding_DeepStore(t *testing.T) {
	t.Parallel()
	const depth = 40
	store := strings.Repeat(`<a xmlns="urn:test">`, depth) + `deep` + strings.Repeat(`</a>`, depth)
	path := strings.Repeat("/ns0:a[1]", depth)
	body := boundControl(`<w:text/>`, "xmlns:ns0='urn:test'", path, "{11111111-2222-3333-4444-555555555555}", "cached") +
		boundControl(`<w:text/>`, "xmlns:ns0='urn:test'", "/ns0:a[1]", "{11111111-2222-3333-4444-555555555555}", "cached")
	got := docText(convertBytes(t, boundPackage(t, body, store), office.Options{}))
	if strings.Count(got, "deep") != 2 {
		t.Errorf("text %q, want the deepest node's text twice", got)
	}
}

// TestDataBinding_VisitsBounded stops the bindings of a document once
// they visited [maxBindingVisits] store nodes in all: the controls past it
// keep their cached text, with a warning, where each walking a large
// store multiplies its size by the controls.
func TestDataBinding_VisitsBounded(t *testing.T) {
	t.Parallel()
	const nodes = 100_000
	store := `<r xmlns="urn:test">` + strings.Repeat(`<e/>`, nodes) + `<v>found</v></r>`
	const id = "{11111111-2222-3333-4444-555555555555}"
	body := strings.Repeat(boundControl(`<w:text/>`, "xmlns:ns0='urn:test'", "/ns0:r[1]/ns0:v[1]", id, "cached"), 64)
	doc := convertBytes(t, boundPackage(t, body, store), office.Options{})
	got := docText(doc)
	if n := strings.Count(got, "found"); n == 0 || n >= 64 {
		t.Errorf("%d controls show the store, want some, not all 64", n)
	}
	if !strings.Contains(got, "cached") {
		t.Errorf("text %q, want the controls past the cap cached", got)
	}
	found := false
	for _, w := range doc.Warnings {
		found = found || strings.Contains(w.Message, "data nodes")
	}
	if !found {
		t.Errorf("warnings %+v, want the cap's", doc.Warnings)
	}
}

// TestPrefixMap reads the prefix mappings of a binding.
func TestPrefixMap(t *testing.T) {
	t.Parallel()
	got := prefixMap(`xmlns:ns0='urn:a' xmlns:ns1="urn:b" xmlns:bad=urn:c`)
	if len(got) != 2 || got["ns0"] != "urn:a" || got["ns1"] != "urn:b" {
		t.Errorf("prefixes %v", got)
	}
}

// FuzzBindingPath parses any expression as a binding path and walks a
// small store with it: neither panics, and a walk returns at most
// maxBoundText bytes.
func FuzzBindingPath(f *testing.F) {
	f.Add("/ns0:inv[1]/ns0:customer[1]")
	f.Add("/*[name()='ns0:inv']/*[name()='f:field' and @ref='x']/@text")
	f.Add("/ns0:inv[")
	f.Add("/ns0:inv[1]/@")
	store, err := ooxml.Parse(context.Background(), []byte(`<inv xmlns="urn:test"><customer id="c7">N</customer><f:field xmlns:f="urn:f" ref="x" text="t"/></inv>`), nil)
	if err != nil {
		f.Fatal(err)
	}
	ns := map[string]string{"ns0": "urn:test", "f": "urn:f"}
	f.Fuzz(func(t *testing.T, expr string) {
		p, ok := parseBindingPath(expr, ns)
		if !ok {
			return
		}
		left := maxBindingVisits
		if v, _ := p.value(store, &left); len(v) > maxBoundText {
			t.Errorf("value of %d bytes", len(v))
		}
	})
}
