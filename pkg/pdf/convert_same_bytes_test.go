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
	{formatHTML, "html/sources/backgrounds", "287c698d7cb7fb342e25f4c79711b8178211ee971ae2d067f1099328836d0555"},
	{formatHTML, "html/sources/images", "70223522f7b7d8f24e2c8a5cf175c8f80c5219d219aa6634261a71ecc518d3cf"},
	{formatHTML, "html/sources/svg", "61debb504f9ad692eae2109e3009bf7ed39e7fc48f3119168a6d6b90d244c87e"},
	{formatHTML, "html/sources/filter-drop-shadow", "5a632d25f3458a092129aa162c9ce41de53546388e32ddc57b190270fce26f01"},
	{formatHTML, "html/sources/text-shadow-blur", "1cfa09825f827f5eda0701a3d8d03742e50a8b093e7a506287b2f8f5907ca37f"},
	{formatMarkdown, "html/sources/markdown-table-align", "4adb76b864d0274b94615ecd0e131d4350b8938ccc784e5424cdd7ea2b6e018d"},
	{formatText, "", "0e4db9f2b09fa9340fbd2159128243e13463cacc2cb782f33da207eb4ce928f6"},
	{formatCSV, "csv/sources/paper-table", "f73035983761a56c117b0c5a008bfb073d396f7b7f2318e5580dc49e8df98c0d"},
	{formatDOCX, "docx/parts/charts-line-area", "79d4bb5b751f6c503fb292677a15ba6ec67912e061b9cb913438df1cf024a763"},
	{formatDOCX, "docx/parts/sink-report", "e38e47ac06d98f04f750e265022694a0aabad6b199221685c2f4f469a6cd9332"},
	{formatDOCX, "docx/parts/shapes-effects-3d", "5aab890eea303e46a1c5b178c5e112be447cf1391fd48ce341582536abd0cde2"},
	{formatXLSX, "xlsx/parts/real_dashboard", "81664339110d89d2845cc24e5e8302c0910f90551477638ab42b584680ed55f2"},
	{formatXLSX, "xlsx/parts/charts_pie_doughnut", "3d4a8159d96114203e194e660f938088f308c989d30583467bdb516e6b31a65b"},
	{formatPPTX, "pptx/parts/chart-pie", "c06b4b7bd8c971d048d1e3c22056e22c72e50def32fa8e548a1656460e65e909"},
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
