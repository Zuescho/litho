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
	{formatHTML, "html/sources/images", "645763d2efac7209bb55317928a72b2586a281ccd5d46fad555b2455cf49a9d6"},
	{formatHTML, "html/sources/svg", "3bf0da51621cd3c1caec593e6b8df56e2be55e90fec65e6dd3d5b620a9f347b4"},
	{formatHTML, "html/sources/filter-drop-shadow", "5a632d25f3458a092129aa162c9ce41de53546388e32ddc57b190270fce26f01"},
	{formatHTML, "html/sources/text-shadow-blur", "1cfa09825f827f5eda0701a3d8d03742e50a8b093e7a506287b2f8f5907ca37f"},
	{formatMarkdown, "html/sources/markdown-table-align", "8ac996dc8c509be3263714182380afb3890df5e7bd278f72667d9eddb8bb8fe5"},
	{formatText, "", "0e4db9f2b09fa9340fbd2159128243e13463cacc2cb782f33da207eb4ce928f6"},
	{formatCSV, "csv/sources/paper-table", "ce7de352962e925d8d84343e765d16f142cb163e75a36ba6b317ac014bd9affd"},
	{formatDOCX, "docx/parts/charts-line-area", "00fc1d42c3e73ee21fc43bd87827f1abd123a769aff052323b9656e996a8ef3a"},
	{formatDOCX, "docx/parts/sink-report", "8829f05259eb2900b4a915495ae272c2920d44dae70a9b79cd20c2a209016147"},
	{formatDOCX, "docx/parts/shapes-effects-3d", "5aab890eea303e46a1c5b178c5e112be447cf1391fd48ce341582536abd0cde2"},
	{formatXLSX, "xlsx/parts/real_dashboard", "bb96e78fad52e708e9e2833cce71adf9ef42f826fe39d3795191fce1695f465d"},
	{formatXLSX, "xlsx/parts/charts_pie_doughnut", "f6f9d8dc3cbf6f5b03e5f489a04b1de9b00321c9e721c0d037c8ffb7dc04e924"},
	{formatPPTX, "pptx/parts/chart-pie", "46abd696916a369dae7c9d448359f21976e1325fed95875dd47bc876b79fbc59"},
	{formatPPTX, "pptx/parts/chart-3d", "934302984b8c67ae81383a5906dfe267d3387d1a658ae15ff90bbea972d1767e"},
	{formatPPTX, "pptx/parts/fill-gradient", "0fd695e7e9bb1c8da5b7ec75619d24e514fbbf735acdcbd5cb38f12c16550b0d"},
	{formatPPTX, "pptx/parts/effects-glow-softedge-reflection", "ac13462570115ac3cec8bab8c9aac1fd068fbc3d230450aabc6770a45cdd10d1"},
	{formatODT, "odt/sources/mixed-sections", "8c40272b95953d2374a0f8c0d45b3d932869a6c92b26bc304c0788388046168a"},
	{formatODS, "ods/sources/mixed-sheets", "178fe921157dca6368fcbab213bad73663894f7a470e39d353fbc5d49c724d5c"},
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
