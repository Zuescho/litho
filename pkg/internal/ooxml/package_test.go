package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

func TestOpen_Errors(t *testing.T) {
	t.Parallel()
	noTypes := minimalPackage()
	delete(noTypes, "[Content_Types].xml")
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"compound file", append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 512)...), office.ErrEncrypted},
		{"not a zip", []byte("hello"), office.ErrMalformed},
		{"no content types", buildZip(t, noTypes), office.ErrMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Open(t.Context(), tc.data); !errors.Is(err, tc.want) {
				t.Fatalf("Open = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPackage_Relationships(t *testing.T) {
	t.Parallel()
	p, err := Open(t.Context(), buildZip(t, minimalPackage()))
	if err != nil {
		t.Fatal(err)
	}
	main, err := p.MainPart(t.Context())
	if err != nil || main != "word/document.xml" {
		t.Fatalf("MainPart = %q, %v", main, err)
	}
	if ct := p.ContentType("/WORD/document.xml"); ct != "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml" {
		t.Errorf("ContentType = %q", ct)
	}
	if ct := p.ContentType("docProps/core.xml"); ct != "application/xml" {
		t.Errorf("default ContentType = %q", ct)
	}
	img, ok := p.RelationshipByID(t.Context(), main, "rId1")
	if !ok || img.Target != "word/media/a.png" || img.External {
		t.Errorf("image relationship = %+v, %v", img, ok)
	}
	link, ok := p.RelationshipByID(t.Context(), main, "rId2")
	if !ok || link.Target != "https://example.com/" || !link.External {
		t.Errorf("hyperlink relationship = %+v, %v", link, ok)
	}
	if _, err := p.Read("word/missing.xml"); !IsMissing(err) {
		t.Errorf("Read missing = %v", err)
	}
	cp, err := p.CoreProperties(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cp.Title != "A title" || cp.Creator != "Ann" || cp.Keywords != "k1, k2" {
		t.Errorf("CoreProperties = %+v", cp)
	}
}

func TestResolveTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, target, want string }{
		{"word/document.xml", "media/image1.png", "word/media/image1.png"},
		{"word/document.xml", "../customXml/item1.xml", "customXml/item1.xml"},
		{"word/document.xml", "/word/styles.xml", "word/styles.xml"},
		{"", "word/document.xml", "word/document.xml"},
		{"word/document.xml", "../../../etc/passwd", "etc/passwd"},
	} {
		if got := ResolveTarget(tc.source, tc.target); got != tc.want {
			t.Errorf("ResolveTarget(%q, %q) = %q, want %q", tc.source, tc.target, got, tc.want)
		}
	}
}

// TestPackage_PartsStopOnCancel checks that the content types and a
// relationships part stop parsing on a cancelled context, within the
// first elements of a part of any length.
func TestPackage_PartsStopOnCancel(t *testing.T) {
	t.Parallel()
	const n = 50_000
	var types, rels strings.Builder
	types.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	rels.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := range n {
		fmt.Fprintf(&types, `<Default Extension="x%d" ContentType="application/xml"/>`, i)
		fmt.Fprintf(&rels, `<Relationship Id="r%d" Type="%s" Target="media/%d.png"/>`, i, RelImage, i)
	}
	types.WriteString(`</Types>`)
	rels.WriteString(`</Relationships>`)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	big := minimalPackage()
	big["[Content_Types].xml"] = types.String()
	if _, err := Open(cancelled, buildZip(t, big)); !errors.Is(err, context.Canceled) {
		t.Errorf("Open on a cancelled context = %v, want context.Canceled", err)
	}

	pkg := minimalPackage()
	pkg["word/_rels/document.xml.rels"] = rels.String()
	p, err := Open(t.Context(), buildZip(t, pkg))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Relationships(cancelled, "word/document.xml"); !errors.Is(err, context.Canceled) {
		t.Errorf("Relationships on a cancelled context = %v, want context.Canceled", err)
	}
	if got := p.RelatedPart(cancelled, "word/document.xml", RelImage); got != "" {
		t.Errorf("RelatedPart on a cancelled context = %q, want none", got)
	}
}

// TestOpen_RefusesAPartNamedTwice checks that a package whose zip names
// one part twice, or two equivalent names, is refused (ECMA-376 Part 2,
// 9.1.1.1.2): readers that pick different entries would read different
// documents.
func TestOpen_RefusesAPartNamedTwice(t *testing.T) {
	t.Parallel()
	for _, second := range []string{"word/document.xml", "Word/Document.XML"} {
		data := buildZip(t, minimalPackage())
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range zr.File {
			if err := zw.Copy(f); err != nil {
				t.Fatal(err)
			}
		}
		w, err := zw.Create(second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("<broken")); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(t.Context(), buf.Bytes()); !errors.Is(err, office.ErrMalformed) {
			t.Errorf("%s twice: Open = %v, want office.ErrMalformed", second, err)
		}
	}
	if _, err := Open(t.Context(), buildZip(t, minimalPackage())); err != nil {
		t.Fatalf("each part once: %v", err)
	}
}

// TestOpenSource_CapsTheParsedParts pins the cap on the compressed bytes
// of the parts a conversion parses: a picture of any size is left out of
// it, the XML parts are not.
func TestOpenSource_CapsTheParsedParts(t *testing.T) {
	t.Parallel()
	parts := minimalPackage()
	parts["word/media/a.png"] = strings.Repeat("\x89PNG pixels ", 50_000)
	data := buildZip(t, parts)
	src := office.NewSource(data)
	if _, err := OpenSource(t.Context(), src, "", 64<<10); err != nil {
		t.Errorf("under 64 KiB of parsed parts: %v", err)
	}
	if _, err := OpenSource(t.Context(), src, "", 64); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("under 64 bytes of parsed parts: %v, want ErrInputTooLarge", err)
	}
	if _, err := OpenSource(t.Context(), src, "", 0); err != nil {
		t.Errorf("without a cap: %v", err)
	}
}

// TestOpenSource_CapsASourceThatIsNoZip pins that a source read and parsed
// whole, a compound file, is refused past the cap by its size, before it is
// read.
func TestOpenSource_CapsASourceThatIsNoZip(t *testing.T) {
	t.Parallel()
	src := office.NewSource([]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1" + strings.Repeat("x", 1024)))
	if _, err := OpenSource(t.Context(), src, "", 512); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("a compound file of 1032 bytes under 512: %v, want ErrInputTooLarge", err)
	}
	if _, err := OpenSource(t.Context(), src, "", 2048); errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("a compound file of 1032 bytes under 2048: %v, want another refusal", err)
	}
}

// TestParseXMLReleasable_KeepsTheStringsCharged pins that a released
// tree gives back its elements and never the bytes of its strings, which a
// caller may keep: a part of many short runs gives most of its charge
// back, one of a few long runs keeps what its text costs.
func TestParseXMLReleasable_KeepsTheStringsCharged(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		runs, size int
		givesBack  bool
	}{
		"short runs": {20_000, 5, true},
		"long runs":  {8, 1 << 20, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parts := minimalPackage()
			// The text is of numbers, not one letter repeated, which would
			// inflate past office.MaxInflateRatio.
			var body strings.Builder
			for i := range tc.runs {
				var text strings.Builder
				for j := 0; text.Len() < tc.size; j++ {
					fmt.Fprintf(&text, "%08x", uint32(i*tc.size+j)*2654435761)
				}
				body.WriteString(`<w:p><w:r><w:t>` + text.String()[:tc.size] + `</w:t></w:r></w:p>`)
			}
			parts["word/document.xml"] = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`
			ctx, mem, end := limits.WithBudget(context.Background(), models.Limits{})
			defer end()
			p, err := Open(ctx, buildZip(t, parts))
			if err != nil {
				t.Fatal(err)
			}
			before := mem.Held()
			_, release, err := p.ParseXMLReleasable(ctx, "word/document.xml", nil)
			if err != nil {
				t.Fatal(err)
			}
			charged := mem.Held() - before
			release(0)
			release(0)
			text := int64(tc.runs * tc.size)
			held := mem.Held() - before
			// The parse charges the elements by the package's thousands, so
			// a part of few elements may be charged a little under its text:
			// the release then gives back nothing.
			if held < min(text, charged) {
				t.Errorf("the budget holds %d bytes of the part after the release, under the %d bytes of text the caller may keep (%d charged)", held, text, charged)
			}
			if held > max(text, charged/4) || (tc.givesBack && held > charged/4) {
				t.Errorf("the budget holds %d of the %d bytes the parse charged, %d bytes of text", held, charged, text)
			}
		})
	}
}

// TestParseXMLReleasable_KeepsWhatTheCallerHolds pins that a release
// keeps charged the elements its caller still holds: of a part of 20,000
// empty paragraphs, a release that keeps half of them leaves half the
// elements' charge held, and a second release that keeps none gives the
// rest back.
func TestParseXMLReleasable_KeepsWhatTheCallerHolds(t *testing.T) {
	t.Parallel()
	parts := minimalPackage()
	parts["word/document.xml"] = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + strings.Repeat(`<w:p/>`, 20_000) + `</w:body></w:document>`
	ctx, mem, end := limits.WithBudget(context.Background(), models.Limits{})
	defer end()
	p, err := Open(ctx, buildZip(t, parts))
	if err != nil {
		t.Fatal(err)
	}
	before := mem.Held()
	_, release, err := p.ParseXMLReleasable(ctx, "word/document.xml", nil)
	if err != nil {
		t.Fatal(err)
	}
	const kept = 10_000
	release(kept)
	if held := mem.Held() - before; held < kept*limits.XMLElementCost {
		t.Errorf("the budget holds %d bytes after a release that keeps %d elements, under their %d", held, kept, kept*limits.XMLElementCost)
	}
	release(0)
	if held := mem.Held() - before; held >= kept*limits.XMLElementCost {
		t.Errorf("the budget holds %d bytes after a release that keeps none", held)
	}
}
