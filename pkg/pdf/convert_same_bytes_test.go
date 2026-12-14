package pdf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sameBytesCorpus is the directory of the converter corpora's committed
// sources, from this package.
const sameBytesCorpus = "../../test/integration/corpus/litho"

// sameBytesCases are the conversions [TestConvert_SameBytesOnEveryMachine]
// pins: text, tables, pictures, gradients, charts and effect bitmaps in
// every format. path is a document or a source directory under
// [sameBytesCorpus]; an Office Open XML case names the directory of its
// parts, zipped by the test.
var sameBytesCases = []struct {
	format testFormat
	path   string
	want   string
}{
	{formatHTML, "html/sources/grid-invoice", "bbeeb8f26e10a8824d8bbfed9c2219b76caa0ac1b2e5a4373f97b822e23c232b"},
	{formatHTML, "html/sources/backgrounds", "ad3d9cb015938c4a8fcc5c80e69b435f51e0b80158c1b7330a8ade04cda9b606"},
	{formatHTML, "html/sources/images", "143a4af9b84427210710f859bf8c6f21ea29fed7bc26ec453a44bfcd43ca7f66"},
	{formatHTML, "html/sources/svg", "61debb504f9ad692eae2109e3009bf7ed39e7fc48f3119168a6d6b90d244c87e"},
	{formatHTML, "html/sources/filter-drop-shadow", "5a632d25f3458a092129aa162c9ce41de53546388e32ddc57b190270fce26f01"},
	{formatHTML, "html/sources/text-shadow-blur", "1cfa09825f827f5eda0701a3d8d03742e50a8b093e7a506287b2f8f5907ca37f"},
	{formatMarkdown, "html/sources/markdown-table-align", "4adb76b864d0274b94615ecd0e131d4350b8938ccc784e5424cdd7ea2b6e018d"},
	{formatText, "", "0e4db9f2b09fa9340fbd2159128243e13463cacc2cb782f33da207eb4ce928f6"},
	{formatCSV, "csv/sources/paper-table", "f73035983761a56c117b0c5a008bfb073d396f7b7f2318e5580dc49e8df98c0d"},
	{formatDOCX, "docx/parts/charts-line-area", "d9d96c0be31dae800330f8e02bc9da10e4a93cc24f802d67ab8fc3a985e5501b"},
	{formatDOCX, "docx/parts/sink-report", "bd4cbe21f778cb99b26ee69ee61a0a7f9a83b50f3e5a6fe88b7e589c1698a3b7"},
	{formatDOCX, "docx/parts/shapes-effects-3d", "5aab890eea303e46a1c5b178c5e112be447cf1391fd48ce341582536abd0cde2"},
	{formatXLSX, "xlsx/parts/real_dashboard", "f176427904719c0244bb181633e45a965ca3ab0f1f006bfa7e98061b3797a8bc"},
	{formatXLSX, "xlsx/parts/charts_pie_doughnut", "9ab07083d7c2069b3c3726cb9a62e21cb01fed0cb4fe129596216fabf05f01ba"},
	{formatPPTX, "pptx/parts/chart-pie", "435df8e71cff749d1319812641a4d8c5ac63b33c54031c2a2da33eb040e4540d"},
	{formatPPTX, "pptx/parts/chart-3d", "71e1ef1356a1ea5cf01adec59ac203f0ac8cd6be6c6a5a17c41ce399f705cbd4"},
	{formatPPTX, "pptx/parts/fill-gradient", "0fd695e7e9bb1c8da5b7ec75619d24e514fbbf735acdcbd5cb38f12c16550b0d"},
	{formatPPTX, "pptx/parts/effects-glow-softedge-reflection", "92c9a6851b1a8f845e50bae166411c411557fa4c1eb31dd5019cc6ac75a843db"},
	{formatODT, "odt/sources/mixed-sections", "8c40272b95953d2374a0f8c0d45b3d932869a6c92b26bc304c0788388046168a"},
	{formatODS, "ods/sources/mixed-sheets", "6d99d178382437ef7516ba65e62f85e2765de9a058c7f6e7c5f568f9c5227a57"},
	{formatODP, "odp/sources/wide-deck", "f58920587536938f585939f6357ab169390422506b39a3578c3530fff9e89747"},
}

// sameBytesText is the source of the plain text case.
const sameBytesText = "Identical input gives identical bytes.\n\tTabbed line\nA line long enough to wrap at the right margin of the default page, so that the converter breaks it once at least, and then once more for good measure.\n"

// TestConvert_SameBytesOnEveryMachine converts a fixed set of documents
// with the fonts of testdata/fonts and compares the SHA-256 of each PDF
// with the one pinned for it. Every machine must write these bytes: amd64,
// arm64, 386 and arm, whatever the CPU. A pin moves only with a change
// that means to move that conversion's output; the change then states why
// and sets the new pin, which the test prints, on every machine that runs
// it. A pin that moves on one machine alone is a fault: an expression
// whose result depends on the machine (see detmath's
// TestPackages_FuseNoMultiplyAdd).
func TestConvert_SameBytesOnEveryMachine(t *testing.T) {
	t.Parallel()
	fonts, err := filepath.Abs(filepath.Join("testdata", "fonts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range sameBytesCases {
		name := string(tc.format)
		if tc.path != "" {
			name += " " + filepath.Base(tc.path)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := sameBytesConvert(t, tc.format, tc.path, fonts)
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); got != tc.want {
				t.Errorf("%s: SHA-256 %s, pinned %s", name, got, tc.want)
			}
		})
	}
}

// sameBytesConvert converts the case at path and returns the PDF.
func sameBytesConvert(t *testing.T, format testFormat, path, fonts string) []byte {
	t.Helper()
	ctx := context.Background()
	var c *Conversion
	switch format {
	case formatText:
		c = FromText(strings.NewReader(sameBytesText), WithConvertFontDirs(fonts))
	case formatHTML, formatMarkdown:
		dir := filepath.Join(sameBytesCorpus, path)
		name := "index.html"
		if format == formatMarkdown {
			name = "index.md"
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if format == formatMarkdown {
			c = FromMarkdown(bytes.NewReader(src), WithConvertFontDirs(fonts), WithResources(os.DirFS(dir)))
		} else {
			c = FromHTML(bytes.NewReader(src), WithConvertFontDirs(fonts), WithResources(os.DirFS(dir)))
		}
	case formatDOCX, formatXLSX, formatPPTX:
		c = fromFormat(format, bytes.NewReader(sameBytesZip(t, filepath.Join(sameBytesCorpus, path))), WithConvertFontDirs(fonts))
	default:
		dir := filepath.Join(sameBytesCorpus, path)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var doc string
		for _, e := range entries {
			if !e.IsDir() && e.Name() != "options.json" {
				doc = filepath.Join(dir, e.Name())
			}
		}
		src, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		c = fromFormat(format, bytes.NewReader(src), WithConvertFontDirs(fonts))
	}
	var out bytes.Buffer
	if _, err := c.WriteTo(ctx, &out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// sameBytesZip returns the package of the parts under dir.
func sameBytesZip(t *testing.T, dir string) []byte {
	t.Helper()
	parts := make(map[string]string)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel == "options.json" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		parts[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return zipParts(t, parts)
}
