package ooxml

import (
	"context"
	"errors"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

func TestParse_AlternateContent(t *testing.T) {
	t.Parallel()
	const doc = `<w:r xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:x="urn:unknown">` +
		`<mc:AlternateContent><mc:Choice Requires="x"><w:t>unknown</w:t></mc:Choice><mc:Choice Requires="wps"><w:t>shape</w:t></mc:Choice><mc:Fallback><w:t>fallback</w:t></mc:Fallback></mc:AlternateContent></w:r>`
	for _, tc := range []struct {
		name       string
		understood []string
		want       string
	}{
		{"choice", []string{NSWPS}, "shape"},
		{"fallback", nil, "fallback"},
	} {
		root, err := Parse(context.Background(), []byte(doc), tc.understood)
		if err != nil {
			t.Fatal(err)
		}
		if len(root.Children) != 1 || root.Children[0].Text != tc.want {
			t.Errorf("%s: children %+v, want one w:t %q", tc.name, root.Children, tc.want)
		}
	}
}

func TestParse_Strict(t *testing.T) {
	t.Parallel()
	root, err := Parse(context.Background(), []byte(`<w:document xmlns:w="http://purl.oclc.org/ooxml/wordprocessingml/main"><w:body w:val="1"/></w:document>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !root.Is(NSW, "document") || root.Child(NSW, "body") == nil {
		t.Fatalf("strict namespace not mapped: %s", root.Space)
	}
	if v, ok := root.Child(NSW, "body").Attr("val"); !ok || v != "1" {
		t.Errorf("Attr(val) = %q, %v", v, ok)
	}
}

func TestParse_Refuses(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat("<a>", MaxDepth+2) + strings.Repeat("</a>", MaxDepth+2)
	for _, tc := range []struct {
		name, doc string
		want      error
	}{
		{"doctype", `<!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]><x>&e;</x>`, office.ErrMalformed},
		{"unknown entity", `<x>&e;</x>`, office.ErrMalformed},
		{"mismatched", `<x><y></x></y>`, office.ErrMalformed},
		{"unclosed", `<x><y>`, office.ErrMalformed},
		{"empty", ``, office.ErrMalformed},
		{"deep", deep, limits.ErrInputTooLarge},
	} {
		if _, err := Parse(context.Background(), []byte(tc.doc), nil); !errors.Is(err, tc.want) {
			t.Errorf("%s: Parse = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestParse_Text(t *testing.T) {
	t.Parallel()
	root, err := Parse(context.Background(), []byte("<p>\n  <t xml:space=\"preserve\">  a &amp; b </t>\n  <t> </t></p>"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if root.Text != "" || len(root.Children) != 2 || root.Children[0].Text != "  a & b " || root.Children[1].Text != " " {
		t.Errorf("text = %q, %+v", root.Text, root.Children)
	}
}

// TestParse_TextSplitIntoManyTokensCopiedOnce pins the gathering of an
// element's character data: 60,000 pieces of text between comments make
// one text of 120,000 bytes, copied a few times, where joining each piece
// to the text so far copies about 3.6 GB.
func TestParse_TextSplitIntoManyTokensCopiedOnce(t *testing.T) {
	const pieces = 60_000
	doc := "<p><t>" + strings.Repeat("ab<!---->", pieces) + "</t><t>c<?x?>d</t></p>"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	root, err := Parse(context.Background(), []byte(doc), nil)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if got := root.Children[0].Text; got != strings.Repeat("ab", pieces) {
		t.Errorf("text of %d bytes, want %d", len(got), 2*pieces)
	}
	if got := root.Children[1].Text; got != "cd" {
		t.Errorf("text = %q, want %q", got, "cd")
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 64<<20 {
		t.Errorf("the parse allocated %d bytes, want at most 64 MiB", alloc)
	}
}

// TestParse_ChargesLongTexts pins the charge of the text a tree keeps:
// a few elements holding 6 MiB of text and attribute values are refused
// under a budget of 4 MiB, which their element count alone would not
// reach, and the same text in elements that average less than their own
// charge is not charged on top of them.
func TestParse_ChargesLongTexts(t *testing.T) {
	long := strings.Repeat("ab ", 1<<20)
	for _, tc := range []struct {
		name string
		doc  string
		want error
	}{
		{"text", "<p><t>" + long + "</t><t>" + long + "</t></p>", limits.ErrMemoryBudget},
		{"text split by comments", "<p><t>" + strings.Repeat(long[:1<<10]+"<!---->", 6<<10) + "</t></p>", limits.ErrMemoryBudget},
		{"attributes", `<p><t v="` + long + `"/><t v="` + long + `"/></p>`, limits.ErrMemoryBudget},
		{"short texts", "<p>" + strings.Repeat("<t>"+long[:200]+"</t>", 4000) + "</p>", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
			defer done()
			if _, err := Parse(ctx, []byte(tc.doc), nil); !errors.Is(err, tc.want) {
				t.Fatalf("Parse = %v, want %v", err, tc.want)
			}
			if tc.want == nil && mem.Held() != 0 {
				t.Errorf("%d bytes held for texts under the elements' share", mem.Held())
			}
		})
	}
}

// TestParseXML_StreamsThePart pins the streamed parse: a part holding a
// comment of random letters past office.MaxXMLTokenBytes, under the part
// cap and the inflate ratio, is refused as too large once the token passes
// the token cap, and a part with a shorter one parses.
func TestParseXML_StreamsThePart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		pad  int
		want error
	}{
		{"one token past the cap", office.MaxXMLTokenBytes + 1, limits.ErrInputTooLarge},
		{"under the cap", 1 << 20, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := minimalPackage()
			r := rand.New(rand.NewPCG(1, 2))
			noise := make([]byte, tc.pad)
			for i := range noise {
				noise[i] = 'a' + byte(r.IntN(26))
			}
			files["word/document.xml"] = `<?xml version="1.0"?><!--` + string(noise) + `-->` + files["word/document.xml"]
			p, err := Open(t.Context(), buildZip(t, files))
			if err != nil {
				t.Fatal(err)
			}
			root, err := p.ParseXML(context.Background(), "word/document.xml", nil)
			if !errors.Is(err, tc.want) || (err == nil && !root.Is(NSW, "document")) {
				t.Fatalf("ParseXML = %v, %v; want %v", root, err, tc.want)
			}
		})
	}
}
