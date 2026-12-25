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
	{formatHTML, "html/sources/grid-invoice", "4eddb56abf5dea428a4e650f10fa0ae12731037fac4527fc2ffb47708c5f3bca"},
	{formatHTML, "html/sources/backgrounds", "93e201a22b83787db96446797d17ba6aa4acb267449e011c482bc48c96e4a888"},
	{formatHTML, "html/sources/images", "901a408b2ecaf1f616a3115095f432ed7ffc3a9269b82170283446f55e858149"},
	{formatHTML, "html/sources/svg", "669789bec92749a67939dc11681cf9435f4525ddfba663e5592e9f1a60dae9b6"},
	{formatHTML, "html/sources/filter-drop-shadow", "600586cb7e3250d0bcc276d435e4db890e4bcf04457091382f41d5f65775c642"},
	{formatHTML, "html/sources/text-shadow-blur", "0b1c47ca934bc25e1452043a9500e2abf9ada2f99548766d95c24b7659908534"},
	{formatMarkdown, "html/sources/markdown-table-align", "82683d45c327dc450f0762bbfa3e3c0d9998d4c9bfde5ce36e6cfd7b1def3b5e"},
	{formatText, "", "45511179927c19a433467902dcbe34c46e12ca2805ffe7970f50afdb55e8b247"},
	{formatCSV, "csv/sources/paper-table", "624cb0d9f09726836e5d413120aaf6e0ec54f5f2fb580c3b4142fa7e0d5ae6ab"},
	{formatDOCX, "docx/parts/charts-line-area", "4bcbce49581aa2564318dab3d16734be83a0bcc07d3671385a492cc729d1af2c"},
	{formatDOCX, "docx/parts/sink-report", "1cb7ba8ba077b354df521b9153b6646acd24bcb629489a41fdea7abf87a76d31"},
	{formatDOCX, "docx/parts/shapes-effects-3d", "3c7c47aca42dacc44f872972b017ffdcf46cb57af11be563ddc7944aebabd9e6"},
	{formatXLSX, "xlsx/parts/real_dashboard", "56439ef90d275fe1b99f85e6302275fb64fbb36e8d3f495b083370905efe66f4"},
	{formatXLSX, "xlsx/parts/charts_pie_doughnut", "4aa47ccbeb31e69e8290f5e4e24d809c49c19528482efd64f7a42c586b896262"},
	{formatPPTX, "pptx/parts/chart-pie", "6d6414c37ecf52a7597e9f4b53b039a67e06e005b66cac5ad7d09ff3304fcbe0"},
	{formatPPTX, "pptx/parts/chart-3d", "8c96ffaf87133d904d7f1dfc686ae3a8ab6735c52cb49748254e1afb2110c153"},
	{formatPPTX, "pptx/parts/fill-gradient", "bbadb3893f5c3a5022205ca35d00eef84c592d24a149e72fdbcfb1242297d424"},
	{formatPPTX, "pptx/parts/effects-glow-softedge-reflection", "fee3fe8c0050624741e152662803024a73e146450cbc7b92ca23c0be8c6f17e9"},
	{formatODT, "odt/sources/mixed-sections", "9a8f35fa614d53b0ccdfbfb1c78ddc8064fce30c53fd184b717d0f6ae80656a4"},
	{formatODS, "ods/sources/mixed-sheets", "47eaa9e69b062686d1e654af09f507d874b822487c59e3fbfd967e7c9509f354"},
	{formatODP, "odp/sources/wide-deck", "ea8a23442afcade4e974340bf91e53f047c482c148f9bea9b2bbdbda989820ee"},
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
