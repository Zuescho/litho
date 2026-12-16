package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gotenberg/litho/internal/imagetest"
)

// stressCorpus is the corpus of large documents `corpus build` generates
// to prove a conversion's memory budget: sources at the input cap, many
// large pictures, sheets of many cells, documents of many pages. Its
// documents are never committed: the build writes the same bytes each
// time.
const stressCorpus = "litho/stress"

// Sizes of the stress documents.
const (
	// stressPhotoWidth and stressPhotoHeight are the sides of a picture of
	// the picture probes: 12 megapixels, a phone camera's photograph.
	stressPhotoWidth, stressPhotoHeight = 4000, 3000
	// stressCellsPerRow is how many fields a row of a CSV probe holds.
	stressCellsPerRow = 10
	// stressDocxPages is how many pages the long DOCX breaks into.
	stressDocxPages = 2000
	// stressSlides is how many slides the long deck holds.
	stressSlides = 500
	// stressFrameChain is how many documents the chain of frames links,
	// each framing the next; stressFrames how many frames the flood
	// holds, each of the same 1 MiB document.
	stressFrameChain = 200
	stressFrames     = 10_000
	// stressFrameTextBytes is the size of the one-line text file a frame
	// of the frame document probe shows: under the 32 MiB a resource may
	// weigh, over the input cap.
	stressFrameTextBytes = 24 << 20
	// stressBorderedSpans bordered inline boxes nest around
	// stressBorderedLines lines, each box cut on every line.
	stressBorderedSpans, stressBorderedLines = 150, 20_000
	// stressDoublingCells cells of a column each join the one above to
	// itself: 2^stressDoublingCells characters by the last.
	stressDoublingCells = 40
	// stressAlikeSpans one-letter spans in one style make a paragraph.
	stressAlikeSpans = 400_000
	// stressSheets sheets of one cell make a workbook.
	stressSheets = 20_000
	// stressSpheres spheres, each 70 cm wide and lit by eight lights,
	// share a slide.
	stressSpheres = 200
	// stressTOCRanges table of contents ranges open in one paragraph over
	// as many spans, each running to the paragraph's end.
	stressTOCRanges = 3000
	// stressTOCTemplateParts parts make an entry template, over
	// stressTOCHeadings headings.
	stressTOCTemplateParts, stressTOCHeadings = 2000, 2000
	// stressCommentRanges comment ranges all overlap in one paragraph.
	stressCommentRanges = 1500
	// stressListOptions options make one list box.
	stressListOptions = 10_000
	// stressTOCFields tables of contents list a heading of one run of
	// stressHeadingTexts texts.
	stressTOCFields, stressHeadingTexts = 32, 200_000
	// stressStyledParagraphs paragraphs each take a style of their own.
	stressStyledParagraphs = 100_000
	// stressPointComments comments mark one point of one paragraph.
	stressPointComments = 5000
	// stressColouredSpans spans each take a colour of their own.
	stressColouredSpans = 50_000
	// stressHyphenWord letters make one word of a paragraph that
	// hyphenates, a few letters a line.
	stressHyphenWord = 1 << 20
	// stressLanguageSpans spans each take a language of their own.
	stressLanguageSpans = 25_000
	// stressFontFamilies families make one font-family list, over
	// stressFamilyWords words of eight scripts.
	stressFontFamilies, stressFamilyWords = 100_000, 20_000
	// stressClasses classes name one element, every other one the first
	// selector of a rule over stressClassSpans spans below it.
	stressClasses, stressClassSpans = 16_000, 50
	// stressKeyedRules rules keyed on one tag each ask for an ancestor
	// class no element has, over stressKeyedSpans elements of that tag.
	stressKeyedRules, stressKeyedSpans = 64_000, 64_000
	// stressListCopies lists each nest stressListDepth levels, an item
	// of one paragraph at each.
	stressListCopies, stressListDepth = 400, 120
	// stressAdjustedSide is the side of the picture stressAdjustedPlaces
	// frames place, each under a luminance of its own: 3.2 billion pixels
	// redrawn, six times what a conversion's effects may paint.
	stressAdjustedSide, stressAdjustedPlaces = 4000, 200
	// stressFixedBoxes boxes make a fixed box, which every page of a
	// document stressFixedInches inches tall paints again.
	stressFixedBoxes, stressFixedInches = 16_000, 20_000
)

// stressDoc is one document of the stress corpus.
type stressDoc struct {
	name string
	// file is the document's file name in its directory; the other files
	// write writes beside it are its resources.
	file string
	// write writes the document and its resources into dir.
	write func(dir string) error
}

// stressDocs lists the documents of the stress corpus, in a fixed order.
func stressDocs() []stressDoc {
	var docs []stressDoc
	for _, mib := range []int{1, 4, 16} {
		docs = append(docs,
			stressDoc{fmt.Sprintf("text-%dmib", mib), "index.txt", func(dir string) error {
				return os.WriteFile(filepath.Join(dir, "index.txt"), stressText(mib<<20), 0o644) //nolint:gosec // testdata is world-readable
			}},
			stressDoc{fmt.Sprintf("html-%dmib", mib), "index.html", func(dir string) error {
				return os.WriteFile(filepath.Join(dir, "index.html"), stressHTML(mib<<20), 0o644) //nolint:gosec // testdata is world-readable
			}},
		)
	}
	for _, kind := range []string{"png", "jpeg"} {
		for _, n := range []int{10, 50} {
			docs = append(docs, stressDoc{fmt.Sprintf("html-%s-%d", kind, n), "index.html", func(dir string) error {
				return writeStressPictures(dir, kind, n)
			}})
		}
	}
	for _, cells := range []int{100_000, 1_000_000} {
		docs = append(docs, stressDoc{fmt.Sprintf("csv-%dk", cells/1000), "index.csv", func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "index.csv"), stressCSV(cells), 0o644) //nolint:gosec // testdata is world-readable
		}})
	}
	docs = append(docs,
		stressDoc{"html-frames-self", "index.html", writeStressSelfFrames},
		stressDoc{fmt.Sprintf("html-frames-chain-%d", stressFrameChain), "index.html", writeStressFrameChain},
		stressDoc{fmt.Sprintf("html-frames-%d", stressFrames), "index.html", writeStressFrameFlood},
		stressDoc{"html-frames-documents", "index.html", writeStressFrameDocuments},
	)
	docs = append(docs,
		stressDoc{"html-picture-decoders", "index.html", writeStressPictureDecoders},
		stressDoc{"html-svg-foreign-nested", "index.html", writeStressPage(stressSVGForeignNested)},
		stressDoc{"html-svg-foreign-markers", "index.html", writeStressPage(stressSVGForeignMarkers)},
		stressDoc{"html-svg-styles", "index.html", writeStressPage(stressSVGStyles)},
		stressDoc{"html-bordered-spans", "index.html", writeStressPage(stressBorderedSpanPage)},
		stressDoc{"html-fixed-box-pages", "index.html", writeStressPage(stressFixedBoxPage)},
		stressDoc{"ods-formula-doubling", "index.ods", writeStressFile("index.ods", stressFormulaDoubling)},
		stressDoc{"ods-many-sheets", "index.ods", writeStressFile("index.ods", stressManySheets)},
		stressDoc{"odp-spans-alike", "index.odp", writeStressFile("index.odp", stressSpansAlike)},
		stressDoc{"odp-spheres", "index.odp", writeStressFile("index.odp", stressSpheresSlide)},
		stressDoc{"odp-picture-adjustments", "index.odp", func(dir string) error {
			data, err := stressAdjustedPictures()
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "index.odp"), data, 0o644) //nolint:gosec // testdata is world-readable
		}},
		stressDoc{"odt-toc-ranges", "index.odt", writeStressOptions("index.odt", `{"updateIndexes": true}`, stressTOCRangesDoc)},
		stressDoc{"odt-toc-template", "index.odt", writeStressOptions("index.odt", `{"updateIndexes": true}`, stressTOCTemplateDoc)},
		stressDoc{"odt-comment-ranges", "index.odt", writeStressOptions("index.odt", `{"exportNotesInMargin": true}`, stressCommentRangesDoc)},
		stressDoc{"ods-list-options", "index.ods", writeStressOptions("index.ods", `{"exportFormFields": true}`, stressListOptionsDoc)},
		stressDoc{"odt-paragraph-styles", "index.odt", writeStressFile("index.odt", stressParagraphStylesODT)},
		stressDoc{"odt-comments-one-point", "index.odt", writeStressOptions("index.odt", `{"comments": "annotations"}`, stressPointCommentsDoc)},
		stressDoc{"html-coloured-spans", "index.html", writeStressPage(stressColouredSpansPage)},
		stressDoc{"html-hyphenated-word", "index.html", writeStressPage(stressHyphenatedWordPage)},
		stressDoc{"html-language-spans", "index.html", writeStressPage(stressLanguageSpansPage)},
		stressDoc{"html-font-families", "index.html", writeStressPage(stressFontFamiliesPage)},
		stressDoc{"html-class-list", "index.html", writeStressPage(stressClassListPage)},
		stressDoc{"html-rules-passed-over", "index.html", writeStressPage(stressRulesPassedOverPage)},
		stressDoc{"odt-deep-lists", "index.odt", writeStressFile("index.odt", stressDeepListsODT)},
		stressDoc{"docx-paragraph-styles", "index.docx", func(dir string) error {
			data, err := stressParagraphStylesDocx()
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "index.docx"), data, 0o644) //nolint:gosec // testdata is world-readable
		}},
		stressDoc{"docx-toc-run-texts", "index.docx", func(dir string) error {
			data, err := stressTOCRunTexts()
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "options.json"), []byte(`{"updateIndexes": true}`+"\n"), 0o644); err != nil { //nolint:gosec // testdata is world-readable
				return err
			}
			return os.WriteFile(filepath.Join(dir, "index.docx"), data, 0o644) //nolint:gosec // testdata is world-readable
		}},
	)
	docs = append(docs, stressDoc{fmt.Sprintf("docx-%dpages", stressDocxPages), "index.docx", func(dir string) error {
		data, err := stressDocx(stressDocxPages)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "index.docx"), data, 0o644) //nolint:gosec // testdata is world-readable
	}})
	docs = append(docs, stressDoc{fmt.Sprintf("pptx-%dslides", stressSlides), "index.pptx", func(dir string) error {
		data, err := stressPptx(stressSlides)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "index.pptx"), data, 0o644) //nolint:gosec // testdata is world-readable
	}})
	return docs
}

// buildStress writes every stress document into <out>/<name>/, replacing
// what an earlier build wrote there.
func buildStress(ctx context.Context, m *Manifest) error {
	out := buildOut(m)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	docs := stressDocs()
	for _, d := range docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir := filepath.Join(out, d.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := d.write(dir); err != nil {
			return fmt.Errorf("%s: %w", d.name, err)
		}
	}
	fmt.Printf("%s: %d stress documents built into %s\n", m.Name, len(docs), out)
	return nil
}

// stressFixtures lists the fixtures of the stress corpus, each the
// directory its document was built into, refusing one not built yet.
func stressFixtures(m *Manifest) ([]Fixture, error) {
	out := buildOut(m)
	docs := stressDocs()
	fixtures := make([]Fixture, 0, len(docs))
	for _, d := range docs {
		dir := filepath.Join(out, d.name)
		if _, err := os.Stat(filepath.Join(dir, d.file)); err != nil {
			return nil, fmt.Errorf("%w: %s is missing (run make corpus-build CORPUS=%s)", errInputsUnfetched, dir, m.Name)
		}
		fixtures = append(fixtures, Fixture{ID: d.name, PDFPath: dir})
	}
	return fixtures, nil
}

// stressWords are the words the text probes are made of.
var stressWords = []string{"lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipiscing", "elit", "sed", "do", "eiusmod", "tempor", "incididunt", "labore", "magna", "aliqua"}

// stressParagraph returns a paragraph of eighty words drawn from r.
func stressParagraph(r *rand.Rand) string {
	var b strings.Builder
	for i := range 80 {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(stressWords[r.IntN(len(stressWords))])
	}
	return b.String()
}

// stressText returns n bytes of paragraphs separated by blank lines.
func stressText(n int) []byte {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed, for the same bytes each build
	var b bytes.Buffer
	for b.Len() < n {
		b.WriteString(stressParagraph(r))
		b.WriteString("\n\n")
	}
	return b.Bytes()[:n]
}

// stressHTML returns an HTML page of paragraphs of n bytes at most.
func stressHTML(n int) []byte {
	const head, tail = "<!doctype html><html><body>\n", "</body></html>\n"
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed, for the same bytes each build
	var b bytes.Buffer
	b.WriteString(head)
	for {
		p := "<p>" + stressParagraph(r) + "</p>\n"
		if b.Len()+len(p)+len(tail) > n {
			break
		}
		b.WriteString(p)
	}
	b.WriteString(tail)
	return b.Bytes()
}

// writeStressPictures writes an HTML page showing n distinct pictures of
// 12 megapixels, each a page wide, and the pictures beside it.
func writeStressPictures(dir, kind string, n int) error {
	var page strings.Builder
	page.WriteString("<!doctype html><html><body>\n")
	img := image.NewRGBA(image.Rect(0, 0, stressPhotoWidth, stressPhotoHeight))
	for i := range n {
		name := fmt.Sprintf("photo-%02d.%s", i, kind)
		fmt.Fprintf(&page, "<p><img src=%q style=\"width:100%%\"></p>\n", name)
		stressPhoto(img, i)
		var buf bytes.Buffer
		var err error
		if kind == "png" {
			err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img)
		} else {
			err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
	}
	page.WriteString("</body></html>\n")
	return os.WriteFile(filepath.Join(dir, "index.html"), []byte(page.String()), 0o644) //nolint:gosec // testdata is world-readable
}

// stressPhoto paints img with gradients that differ for each index i, so
// every picture of a page is distinct.
func stressPhoto(img *image.RGBA, i int) {
	b := img.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 255 / b.Dx()), G: uint8(y * 255 / b.Dy()), B: uint8((x + y + 37*i) % 256), A: 255}) //nolint:gosec // each value is reduced below 256
		}
	}
}

// stressCSV returns a CSV of cells fields, numbers and short words,
// [stressCellsPerRow] a row.
func stressCSV(cells int) []byte {
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // a fixed seed, for the same bytes each build
	var b bytes.Buffer
	for i := range cells {
		c := i % stressCellsPerRow
		if c > 0 {
			b.WriteByte(',')
		}
		if c%2 == 0 {
			fmt.Fprintf(&b, "%d", r.IntN(1_000_000))
		} else {
			fmt.Fprintf(&b, "w%d", r.IntN(1000))
		}
		if c == stressCellsPerRow-1 {
			b.WriteByte('\n')
		}
	}
	return b.Bytes()
}

// stressDocx returns a WordprocessingML document of pages pages, each a
// paragraph of text ending in a page break.
func stressDocx(pages int) ([]byte, error) {
	r := rand.New(rand.NewPCG(5, 6)) //nolint:gosec // a fixed seed, for the same bytes each build
	var body strings.Builder
	for i := range pages {
		fmt.Fprintf(&body, `<w:p><w:r><w:t>Page %d. %s</w:t></w:r></w:p>`, i+1, stressParagraph(r))
		if i < pages-1 {
			body.WriteString(`<w:p><w:r><w:br w:type="page"/></w:r></w:p>`)
		}
	}
	return zipPackage(map[string][]byte{
		contentTypesPart: []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`),
		"_rels/.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr></w:body></w:document>`),
	})
}

// The namespaces and relationship types of the stress deck's parts.
const (
	stressPresentationNS = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
		`xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	stressRelNS    = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
	stressRelTypes = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	stressPMLTypes = "application/vnd.openxmlformats-officedocument.presentationml."
	// stressPhFill is a theme fill in the placeholder colour.
	stressPhFill = `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
)

// stressPptx returns a PresentationML deck of n slides on one master
// and one layout, each a title and a bulleted paragraph of text.
func stressPptx(n int) ([]byte, error) {
	r := rand.New(rand.NewPCG(7, 8)) //nolint:gosec // a fixed seed, for the same bytes each build
	rel := func(id, typ, target string) string {
		return `<Relationship Id="` + id + `" Type="` + stressRelTypes + typ + `" Target="` + target + `"/>`
	}
	rels := func(body string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships ` + stressRelNS + `>` + body + `</Relationships>`)
	}
	// Every shape spans the slide's width but for half-inch margins.
	shape := func(id int, ph, y, h, body string) string {
		return fmt.Sprintf(`<p:sp><p:nvSpPr><p:cNvPr id="%d" name="Shape %d"/><p:cNvSpPr/><p:nvPr>%s</p:nvPr></p:nvSpPr>`+
			`<p:spPr><a:xfrm><a:off x="457200" y="%s"/><a:ext cx="8229600" cy="%s"/></a:xfrm></p:spPr><p:txBody><a:bodyPr/><a:lstStyle/>%s</p:txBody></p:sp>`,
			id, id, ph, y, h, body)
	}
	tree := func(shapes string) string {
		return `<p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>` + shapes + `</p:spTree></p:cSld>`
	}
	masterShapes := shape(2, `<p:ph type="title"/>`, "274638", "1143000", `<a:p><a:endParaRPr/></a:p>`) +
		shape(3, `<p:ph type="body" idx="1"/>`, "1600200", "4525963", `<a:p><a:endParaRPr/></a:p>`)
	parts := map[string][]byte{
		"_rels/.rels": rels(`<Relationship Id="rId1" Type="` + stressRelTypes + `officeDocument" Target="ppt/presentation.xml"/>`),
		"ppt/theme/theme1.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><a:theme ` + stressPresentationNS + ` name="Stress"><a:themeElements>` +
			`<a:clrScheme name="Stress"><a:dk1><a:srgbClr val="000000"/></a:dk1><a:lt1><a:srgbClr val="FFFFFF"/></a:lt1><a:dk2><a:srgbClr val="1F497D"/></a:dk2><a:lt2><a:srgbClr val="EEECE1"/></a:lt2>` +
			`<a:accent1><a:srgbClr val="4F81BD"/></a:accent1><a:accent2><a:srgbClr val="C0504D"/></a:accent2><a:accent3><a:srgbClr val="9BBB59"/></a:accent3>` +
			`<a:accent4><a:srgbClr val="8064A2"/></a:accent4><a:accent5><a:srgbClr val="4BACC6"/></a:accent5><a:accent6><a:srgbClr val="F79646"/></a:accent6>` +
			`<a:hlink><a:srgbClr val="0000FF"/></a:hlink><a:folHlink><a:srgbClr val="800080"/></a:folHlink></a:clrScheme>` +
			`<a:fontScheme name="Stress"><a:majorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:majorFont>` +
			`<a:minorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:minorFont></a:fontScheme>` +
			`<a:fmtScheme name="Stress"><a:fillStyleLst>` + strings.Repeat(stressPhFill, 3) + `</a:fillStyleLst>` +
			`<a:lnStyleLst><a:ln w="9525"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln><a:ln w="25400"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln><a:ln w="38100"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln></a:lnStyleLst>` +
			`<a:effectStyleLst><a:effectStyle><a:effectLst/></a:effectStyle><a:effectStyle><a:effectLst/></a:effectStyle><a:effectStyle><a:effectLst/></a:effectStyle></a:effectStyleLst>` +
			`<a:bgFillStyleLst>` + strings.Repeat(stressPhFill, 3) + `</a:bgFillStyleLst></a:fmtScheme>` +
			`</a:themeElements></a:theme>`),
		"ppt/slideMasters/slideMaster1.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:sldMaster ` + stressPresentationNS + `>` + tree(masterShapes) +
			`<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>` +
			`<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst>` +
			`<p:txStyles><p:titleStyle><a:lvl1pPr algn="ctr"><a:defRPr sz="4400"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill><a:latin typeface="+mj-lt"/></a:defRPr></a:lvl1pPr></p:titleStyle>` +
			`<p:bodyStyle><a:lvl1pPr marL="342900" indent="-342900"><a:buFont typeface="Arial"/><a:buChar char="&#8226;"/><a:defRPr sz="2000"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill><a:latin typeface="+mn-lt"/></a:defRPr></a:lvl1pPr></p:bodyStyle>` +
			`<p:otherStyle><a:lvl1pPr><a:defRPr sz="1800"/></a:lvl1pPr></p:otherStyle></p:txStyles></p:sldMaster>`),
		"ppt/slideMasters/_rels/slideMaster1.xml.rels": rels(rel("rId1", "slideLayout", "../slideLayouts/slideLayout1.xml") + rel("rId2", "theme", "../theme/theme1.xml")),
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:sldLayout ` + stressPresentationNS + ` type="obj">` +
			tree(shape(2, `<p:ph type="title"/>`, "274638", "1143000", `<a:p><a:endParaRPr/></a:p>`)+
				shape(3, `<p:ph idx="1"/>`, "1600200", "4525963", `<a:p><a:endParaRPr/></a:p>`)) +
			`<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sldLayout>`),
		"ppt/slideLayouts/_rels/slideLayout1.xml.rels": rels(rel("rId1", "slideMaster", "../slideMasters/slideMaster1.xml")),
	}
	var types, ids, presRels strings.Builder
	presRels.WriteString(rel("rId1", "slideMaster", "slideMasters/slideMaster1.xml") + rel("rId2", "theme", "theme/theme1.xml"))
	for i := range n {
		name := fmt.Sprintf("slide%d.xml", i+1)
		fmt.Fprintf(&types, `<Override PartName="/ppt/slides/%s" ContentType="%sslide+xml"/>`, name, stressPMLTypes)
		fmt.Fprintf(&ids, `<p:sldId id="%d" r:id="rId%d"/>`, 256+i, i+3)
		presRels.WriteString(rel(fmt.Sprintf("rId%d", i+3), "slide", "slides/"+name))
		body := `<a:p><a:r><a:rPr lang="en-US"/><a:t>` + stressParagraph(r) + `</a:t></a:r></a:p>`
		parts["ppt/slides/"+name] = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:sld ` + stressPresentationNS + `>` +
			tree(shape(2, `<p:ph type="title"/>`, "274638", "1143000", fmt.Sprintf(`<a:p><a:r><a:rPr lang="en-US"/><a:t>Slide %d</a:t></a:r></a:p>`, i+1))+
				shape(3, `<p:ph idx="1"/>`, "1600200", "4525963", body)) +
			`<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sld>`)
		parts["ppt/slides/_rels/"+name+".rels"] = rels(rel("rId1", "slideLayout", "../slideLayouts/slideLayout1.xml"))
	}
	parts["ppt/presentation.xml"] = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:presentation ` + stressPresentationNS + `>` +
		`<p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:sldIdLst>` + ids.String() + `</p:sldIdLst>` +
		`<p:sldSz cx="9144000" cy="6858000" type="screen4x3"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`)
	parts["ppt/_rels/presentation.xml.rels"] = rels(presRels.String())
	parts[contentTypesPart] = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/ppt/presentation.xml" ContentType="` + stressPMLTypes + `presentation.main+xml"/>` +
		`<Override PartName="/ppt/slideMasters/slideMaster1.xml" ContentType="` + stressPMLTypes + `slideMaster+xml"/>` +
		`<Override PartName="/ppt/slideLayouts/slideLayout1.xml" ContentType="` + stressPMLTypes + `slideLayout+xml"/>` +
		`<Override PartName="/ppt/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/>` +
		types.String() + `</Types>`)
	return zipPackage(parts)
}

// writeStressSelfFrames writes a page that frames itself fifty times and
// a pair of documents that frame each other, as index.html, a.html and
// b.html.
func writeStressSelfFrames(dir string) error {
	page := "<!doctype html><html><body><p>A page framing itself.</p>\n" +
		strings.Repeat(`<iframe src="index.html#self" width="600" height="400"></iframe>`+"\n", 50) +
		`<iframe src="a.html" width="600" height="400"></iframe></body></html>` + "\n"
	files := map[string]string{
		"index.html": page,
		"a.html":     `<!doctype html><p>A frames B.</p><iframe src="b.html" width="580" height="380"></iframe>` + "\n",
		"b.html":     `<!doctype html><p>B frames A.</p><iframe src="a.html?again" width="560" height="360"></iframe><iframe src="a.html" width="560" height="360"></iframe>` + "\n",
	}
	for _, name := range []string{"index.html", "a.html", "b.html"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(files[name]), 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
	}
	return nil
}

// writeStressFrameChain writes a page framing the first of
// [stressFrameChain] documents, each framing the next.
func writeStressFrameChain(dir string) error {
	frame := func(i int) string {
		return fmt.Sprintf(`<iframe src="d%03d.html" width="600" height="400"></iframe>`, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><p>A chain of frames.</p>"+frame(0)+"\n"), 0o644); err != nil { //nolint:gosec // testdata is world-readable
		return err
	}
	for i := range stressFrameChain {
		doc := fmt.Sprintf("<!doctype html><p>Document %d.</p>%s\n", i, frame(i+1))
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("d%03d.html", i)), []byte(doc), 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
	}
	return nil
}

// writeStressFrameDocuments writes a page whose frames, objects and embeds
// show files that are no HTML document: a text file of
// [stressFrameTextBytes] on one line, a PNG of 100,000 by 100,000 pixels
// whose data holds one row, an SVG drawing that draws itself, then a
// paragraph after them.
func writeStressFrameDocuments(dir string) error {
	page := `<!doctype html><html><body><p>Frames of files.</p>
<iframe src="long.txt" width="600" height="400"></iframe>
<object data="long.txt" type="text/plain" width="600" height="100"></object>
<iframe src="bomb.png" width="300" height="150"></iframe>
<object data="bomb.png" width="300" height="150">The bomb's fallback.</object>
<embed src="bomb.png" width="300" height="150">
<iframe src="self.svg" width="300" height="150"></iframe>
<p>After the frames.</p></body></html>
`
	line := bytes.Repeat([]byte("lorem ipsum dolor sit amet "), stressFrameTextBytes/27)
	self := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="100" height="50">` +
		`<rect width="100" height="50" fill="teal"/><image href="self.svg" width="50" height="25"/><image xlink:href="self.svg#x" x="50" width="50" height="25"/></svg>` + "\n"
	files := []struct {
		name string
		data []byte
	}{
		{"index.html", []byte(page)},
		{"long.txt", line},
		{"bomb.png", imagetest.PNGBomb()},
		{"self.svg", []byte(self)},
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
	}
	return nil
}

// writeStressFrameFlood writes a page of [stressFrames] frames of one
// document of 1 MiB of paragraphs, page.html.
func writeStressFrameFlood(dir string) error {
	page := "<!doctype html><html><body><p>A flood of frames.</p>\n" +
		strings.Repeat(`<iframe src="page.html" width="300" height="150"></iframe>`+"\n", stressFrames) + "</body></html>\n"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o644); err != nil { //nolint:gosec // testdata is world-readable
		return err
	}
	return os.WriteFile(filepath.Join(dir, "page.html"), stressHTML(1<<20), 0o644) //nolint:gosec // testdata is world-readable
}

// writeStressPage returns a writer of what page returns, alone in its
// directory.
func writeStressPage(page func() string) func(dir string) error {
	return func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "index.html"), []byte(page()), 0o644) //nolint:gosec // testdata is world-readable
	}
}

// writeStressFile returns a writer of the file name of dir holding what
// content returns.
func writeStressFile(name string, content func() string) func(dir string) error {
	return func(dir string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte(content()), 0o644) //nolint:gosec // testdata is world-readable
	}
}

// writeStressOptions returns a writer of the file name of dir holding what
// content returns, beside an options.json of options.
func writeStressOptions(name, options string, content func() string) func(dir string) error {
	return func(dir string) error {
		if err := os.WriteFile(filepath.Join(dir, "options.json"), []byte(options+"\n"), 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
		return os.WriteFile(filepath.Join(dir, name), []byte(content()), 0o644) //nolint:gosec // testdata is world-readable
	}
}

// stressFlatODT returns a flat text document of the body text.
func stressFlatODT(text string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><office:document ` + stressODFNS + ` xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.text">` +
		`<office:body><office:text>` + text + `</office:text></office:body></office:document>`
}

// stressTOC is a table of contents of every outline level whose stored
// body is stale, and whose source holds extra.
func stressTOC(extra string) string {
	return `<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="10">` + extra +
		`</text:table-of-content-source><text:index-body><text:p>stale</text:p></text:index-body></text:table-of-content>`
}

// stressTOCRangesDoc returns a text whose table of contents takes its
// entries from stressTOCRanges ranges opened in one paragraph before as
// many spans, none closed.
func stressTOCRangesDoc() string {
	var b strings.Builder
	b.WriteString(stressTOC("") + `<text:p>`)
	for i := range stressTOCRanges {
		fmt.Fprintf(&b, `<text:toc-mark-start text:id="m%d"/>`, i)
	}
	b.WriteString(strings.Repeat(`<text:span>ab</text:span>`, stressTOCRanges))
	b.WriteString(`</text:p>`)
	return stressFlatODT(b.String())
}

// stressTOCTemplateDoc returns a text of stressTOCHeadings headings whose
// table of contents lays each entry out by a template of
// stressTOCTemplateParts parts.
func stressTOCTemplateDoc() string {
	template := `<text:table-of-content-entry-template text:outline-level="1">` +
		strings.Repeat(`<text:index-entry-text/><text:index-entry-tab-stop style:type="right"/>`, stressTOCTemplateParts/2) + `</text:table-of-content-entry-template>`
	var b strings.Builder
	b.WriteString(stressTOC(template))
	for i := range stressTOCHeadings {
		fmt.Fprintf(&b, `<text:h text:outline-level="1">Heading %d</text:h>`, i)
	}
	return stressFlatODT(b.String())
}

// stressCommentRangesDoc returns a paragraph of stressCommentRanges
// comment ranges, each opened before a span of its own and all closed at
// the paragraph's end.
func stressCommentRangesDoc() string {
	var b strings.Builder
	b.WriteString(`<text:p>Overlapping comments. `)
	for i := range stressCommentRanges {
		fmt.Fprintf(&b, `<office:annotation office:name="c%d"><dc:creator>A</dc:creator><text:p>Note %d.</text:p></office:annotation><text:span>w</text:span>`, i, i)
	}
	b.WriteString(strings.Repeat("word ", 2000))
	for i := range stressCommentRanges {
		fmt.Fprintf(&b, `<office:annotation-end office:name="c%d"/>`, i)
	}
	b.WriteString(`</text:p>`)
	return stressFlatODT(b.String())
}

// stressListOptionsDoc returns a sheet holding a list box of
// stressListOptions options.
func stressListOptionsDoc() string {
	var b strings.Builder
	b.WriteString(`<table:table table:name="S"><office:forms><form:form form:name="F"><form:listbox form:name="L" form:id="c1" form:size="3">`)
	for i := range stressListOptions {
		fmt.Fprintf(&b, `<form:option form:label="Option %d"/>`, i)
	}
	b.WriteString(`</form:listbox></form:form></office:forms><table:shapes><draw:control draw:name="L" svg:x="1cm" svg:y="1cm" svg:width="4cm" svg:height="3cm" draw:control="c1"/></table:shapes>` +
		`<table:table-row><table:table-cell office:value-type="string"><text:p>Options.</text:p></table:table-cell></table:table-row></table:table>`)
	return strings.Replace(stressFlatODS(b.String()), `<office:document `, `<office:document xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" `, 1)
}

// stressTOCRunTexts returns a WordprocessingML document of stressTOCFields
// tables of contents over one heading of a run of stressHeadingTexts
// texts, each table's entry a copy of the heading's runs.
func stressTOCRunTexts() ([]byte, error) {
	toc := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">TOC \o "1-3" \h \u</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		`<w:p><w:r><w:t>stale</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	body := `<w:p><w:r><w:t>Tables of contents.</w:t></w:r></w:p>` + strings.Repeat(toc, stressTOCFields) +
		`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r>` + strings.Repeat(`<w:t>ab</w:t>`, stressHeadingTexts) + `</w:r></w:p>`
	return zipPackage(map[string][]byte{
		contentTypesPart: []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`),
		"_rels/.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr></w:body></w:document>`),
	})
}

// stressParagraphStylesODT returns a text of stressStyledParagraphs
// paragraphs, each of an automatic style of its own.
func stressParagraphStylesODT() string {
	var styles, body strings.Builder
	for i := range stressStyledParagraphs {
		fmt.Fprintf(&styles, `<style:style style:name="P%d" style:family="paragraph"><style:text-properties fo:color="#%06x"/></style:style>`, i, i)
		fmt.Fprintf(&body, `<text:p text:style-name="P%d">P%d.</text:p>`, i, i)
	}
	return strings.Replace(stressFlatODT(body.String()), `<office:body>`, `<office:automatic-styles>`+styles.String()+`</office:automatic-styles><office:body>`, 1)
}

// stressDeepListsODT returns a text of stressListCopies lists, each
// nesting stressListDepth levels.
func stressDeepListsODT() string {
	list := `<text:p>leaf</text:p>`
	for i := range stressListDepth {
		list = fmt.Sprintf(`<text:list><text:list-item><text:p>item %d</text:p>%s</text:list-item></text:list>`, i, list)
	}
	return stressFlatODT(strings.Repeat(list, stressListCopies))
}

// stressPointCommentsDoc returns a paragraph whose one point holds
// stressPointComments comments, each a mark of its own on one page.
func stressPointCommentsDoc() string {
	var b strings.Builder
	b.WriteString(`<text:p>Comments at one point. `)
	for i := range stressPointComments {
		fmt.Fprintf(&b, `<office:annotation><dc:creator>A</dc:creator><text:p>Note %d.</text:p></office:annotation>`, i)
	}
	b.WriteString(`end.</text:p>`)
	return stressFlatODT(b.String())
}

// stressColouredSpansPage returns a paragraph of stressColouredSpans
// spans, each of a colour of its own.
func stressColouredSpansPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><p>Coloured spans.</p><p>`)
	for i := range stressColouredSpans {
		fmt.Fprintf(&b, `<span style="color:#%06x">w%d </span>`, i*7919%0xffffff, i)
	}
	b.WriteString("</p>\n")
	return b.String()
}

// stressHyphenatedWordPage returns a paragraph of one word of
// stressHyphenWord letters that hyphenates in a column of a few letters.
func stressHyphenatedWordPage() string {
	return `<!doctype html><p>Hyphenated word.</p><p lang="en" style="hyphens:auto;overflow-wrap:break-word;width:30pt">` +
		strings.Repeat("abcdefghij", stressHyphenWord/10) + "</p>\n"
}

// stressLanguageSpansPage returns a paragraph of stressLanguageSpans
// spans, each of a language of its own.
func stressLanguageSpansPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><p>Language spans.</p><p>`)
	for i := range stressLanguageSpans {
		fmt.Fprintf(&b, `<span lang="x%c%c%c">w%d </span>`, 'a'+i%26, 'a'+i/26%26, 'a'+i/676%26, i)
	}
	b.WriteString("</p>\n")
	return b.String()
}

// stressFontFamiliesPage returns a paragraph of stressFamilyWords words
// of eight scripts under a font-family list of stressFontFamilies
// families no font has.
func stressFontFamiliesPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><p>Font families.</p><p style="font-family:`)
	for i := range stressFontFamilies {
		fmt.Fprintf(&b, "f%d,", i)
	}
	b.WriteString(`serif">`)
	words := []string{"abc", "αβγ", "абв", "漢字", "אבג", "ابت", "กขค", "😀"}
	for i := range stressFamilyWords {
		b.WriteString(words[i*7919%len(words)])
		b.WriteByte(' ')
	}
	b.WriteString("</p>\n")
	return b.String()
}

// stressClassListPage returns a division of stressClasses classes over
// stressClassSpans spans, under a style sheet of a rule for every other
// class, each naming the spans below it.
func stressClassListPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>`)
	for i := 0; i < stressClasses; i += 2 {
		fmt.Fprintf(&b, ".k%d span{color:#%06x}", i, i*997&0xffffff)
	}
	b.WriteString(`</style><p>Class list.</p><div class="`)
	for i := range stressClasses {
		fmt.Fprintf(&b, "k%d ", i)
	}
	b.WriteString(`">`)
	b.WriteString(strings.Repeat("<span>s</span>", stressClassSpans))
	b.WriteString("</div>\n")
	return b.String()
}

// stressRulesPassedOverPage returns stressKeyedSpans spans under a style
// sheet of stressKeyedRules rules for spans, each below a class no element
// has.
func stressRulesPassedOverPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>`)
	for i := range stressKeyedRules {
		fmt.Fprintf(&b, ".c%d span{color:red}", i)
	}
	b.WriteString(`</style><p>Rules passed over.</p><div><div>`)
	b.WriteString(strings.Repeat("<span>s</span>", stressKeyedSpans))
	b.WriteString("</div></div>\n")
	return b.String()
}

// stressParagraphStylesDocx returns a WordprocessingML document of
// stressStyledParagraphs paragraphs, each of a paragraph style of its own.
func stressParagraphStylesDocx() ([]byte, error) {
	var styles, body strings.Builder
	for i := range stressStyledParagraphs {
		fmt.Fprintf(&styles, `<w:style w:type="paragraph" w:styleId="P%d"><w:name w:val="P%d"/><w:pPr><w:ind w:left="%d"/></w:pPr><w:rPr><w:color w:val="%06X"/></w:rPr></w:style>`, i, i, i%997, i)
		fmt.Fprintf(&body, `<w:p><w:pPr><w:pStyle w:val="P%d"/></w:pPr><w:r><w:t>Paragraph %d.</w:t></w:r></w:p>`, i, i)
	}
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	return zipPackage(map[string][]byte{
		contentTypesPart: []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
			`<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/></Types>`),
		"_rels/.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`),
		"word/styles.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles ` + w + `>` + styles.String() + `</w:styles>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document ` + w + `><w:body>` + body.String() +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr></w:body></w:document>`),
	})
}

// stressBorderedSpanPage returns a paragraph of stressBorderedLines lines
// inside stressBorderedSpans nested bordered inline boxes: each box is cut
// into a fragment a line, three million border fragments in all.
func stressBorderedSpanPage() string {
	return `<!doctype html><p>Nested bordered boxes.</p><p>` + strings.Repeat(`<span style="border:1px solid">`, stressBorderedSpans) +
		strings.Repeat("word<br>", stressBorderedLines) + strings.Repeat(`</span>`, stressBorderedSpans) + "</p>\n"
}

// stressFixedBoxPage returns a fixed box of stressFixedBoxes small boxes
// over a document stressFixedInches inches tall: every page paints the
// box again, about 2,000 copies of each of its boxes.
func stressFixedBoxPage() string {
	return fmt.Sprintf(`<!doctype html><style>.f{position:fixed;top:0;left:0;width:300px} .f i{display:inline-block;width:1px;height:1px;background:red}</style>`+
		`<div class="f">%s</div><p>Fixed boxes.</p><div style="height:%din"></div>`+"\n", strings.Repeat("<i></i>", stressFixedBoxes), stressFixedInches)
}

// stressODFNS declares the namespaces of the flat OpenDocument probes.
const stressODFNS = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" ` +
	`xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" ` +
	`xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" ` +
	`xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"`

// stressFlatODS returns a flat spreadsheet document of the tables body.
func stressFlatODS(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><office:document ` + stressODFNS + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">` +
		`<office:body><office:spreadsheet>` + body + `</office:spreadsheet></office:body></office:document>`
}

// stressFormulaDoubling returns a sheet whose column A starts with "ab"
// and holds below it stressDoublingCells formulas, each joining the cell
// above to itself.
func stressFormulaDoubling() string {
	var b strings.Builder
	b.WriteString(`<table:table table:name="S"><table:table-row><table:table-cell table:formula="of:=&quot;ab&quot;" office:value-type="string" office:string-value="ab"><text:p>ab</text:p></table:table-cell></table:table-row>`)
	for i := 2; i <= stressDoublingCells; i++ {
		fmt.Fprintf(&b, `<table:table-row><table:table-cell table:formula="of:=[.A%d]&amp;[.A%d]" office:value-type="string" office:string-value="x"><text:p>x</text:p></table:table-cell></table:table-row>`, i-1, i-1)
	}
	b.WriteString(`</table:table>`)
	return stressFlatODS(b.String())
}

// stressManySheets returns a workbook of stressSheets sheets of one cell.
func stressManySheets() string {
	var b strings.Builder
	for i := range stressSheets {
		fmt.Fprintf(&b, `<table:table table:name="S%d"><table:table-row><table:table-cell office:value-type="float" office:value="%d"><text:p>%d</text:p></table:table-cell></table:table-row></table:table>`, i, i, i)
	}
	return stressFlatODS(b.String())
}

// stressSpansAlike returns a slide whose one paragraph is stressAlikeSpans
// one-letter spans in one style.
func stressSpansAlike() string {
	return `<?xml version="1.0" encoding="UTF-8"?><office:document ` + stressODFNS + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.presentation">` +
		`<office:automatic-styles><style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout></office:automatic-styles>` +
		`<office:master-styles><style:master-page style:name="Default" style:page-layout-name="pm1"/></office:master-styles>` +
		`<office:body><office:presentation><draw:page draw:name="p1" draw:master-page-name="Default">` +
		`<draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="10cm"><draw:text-box><text:p>` + strings.Repeat(`<text:span>a</text:span>`, stressAlikeSpans) +
		`</text:p></draw:text-box></draw:frame></draw:page></office:presentation></office:body></office:document>`
}

// stressSpheresSlide returns a slide of stressSpheres 3-D scenes, each a
// sphere 70 cm wide lit by eight lights with highlights.
func stressSpheresSlide() string {
	light := `<dr3d:light dr3d:diffuse-color="#cccccc" dr3d:direction="(0.57 0.57 0.57)" dr3d:enabled="true" dr3d:specular="true"/>`
	scene := `<dr3d:scene svg:x="0cm" svg:y="0cm" svg:width="70cm" svg:height="70cm" dr3d:vrp="(0 0 16885.7142857143)" dr3d:projection="perspective" dr3d:ambient-color="#666666">` +
		strings.Repeat(light, 8) + `<dr3d:sphere/></dr3d:scene>`
	return `<?xml version="1.0" encoding="UTF-8"?><office:document ` + stressODFNS + ` xmlns:dr3d="urn:oasis:names:tc:opendocument:xmlns:dr3d:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.presentation">` +
		`<office:automatic-styles><style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout></office:automatic-styles>` +
		`<office:master-styles><style:master-page style:name="Default" style:page-layout-name="pm1"/></office:master-styles>` +
		`<office:body><office:presentation><draw:page draw:name="p1" draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="2cm"><draw:text-box><text:p>Spheres.</text:p></draw:text-box></draw:frame>` +
		strings.Repeat(scene, stressSpheres) + `</draw:page></office:presentation></office:body></office:document>`
}

// stressAdjustedPictures returns a presentation that places one picture
// of stressAdjustedSide pixels a side stressAdjustedPlaces times, ten a
// slide, each frame under a graphic style of a luminance of its own.
func stressAdjustedPictures() ([]byte, error) {
	img := image.NewPaletted(image.Rect(0, 0, stressAdjustedSide, stressAdjustedSide), color.Palette{color.NRGBA{R: 200, G: 60, B: 30, A: 255}})
	var pic bytes.Buffer
	if err := png.Encode(&pic, img); err != nil {
		return nil, err
	}
	var styles, pages strings.Builder
	for i := range stressAdjustedPlaces {
		fmt.Fprintf(&styles, `<style:style style:name="gr%d" style:family="graphic"><style:graphic-properties draw:luminance="%d%%" draw:contrast="%d%%"/></style:style>`, i, i%41-20, i/41-2)
		if i%10 == 0 {
			if i > 0 {
				pages.WriteString(`</draw:page>`)
			}
			fmt.Fprintf(&pages, `<draw:page draw:name="p%d" draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="2cm"><draw:text-box><text:p>Adjusted pictures.</text:p></draw:text-box></draw:frame>`, i/10+1)
		}
		fmt.Fprintf(&pages, `<draw:frame draw:style-name="gr%d" svg:x="%dcm" svg:y="5cm" svg:width="2cm" svg:height="2cm"><draw:image xlink:href="Pictures/p.png"/></draw:frame>`, i, 1+i%10*2)
	}
	pages.WriteString(`</draw:page>`)
	const mime = "application/vnd.oasis.opendocument.presentation"
	return zipPackage(map[string][]byte{
		"mimetype": []byte(mime),
		"META-INF/manifest.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.3">` +
			`<manifest:file-entry manifest:full-path="/" manifest:media-type="` + mime + `"/><manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>` +
			`<manifest:file-entry manifest:full-path="Pictures/p.png" manifest:media-type="image/png"/></manifest:manifest>`),
		"Pictures/p.png": pic.Bytes(),
		"content.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><office:document-content ` + stressODFNS + ` xmlns:xlink="http://www.w3.org/1999/xlink" office:version="1.3">` +
			`<office:automatic-styles>` + styles.String() + `</office:automatic-styles>` +
			`<office:body><office:presentation>` + pages.String() + `</office:presentation></office:body></office:document-content>`),
	})
}

// stressSVGForeignNested returns a page whose drawing's foreign object
// holds a drawing at a size of its own with a foreign object of its own:
// the inner layout runs inside the outer one.
func stressSVGForeignNested() string {
	return `<!doctype html><p>A drawing in a drawing.</p><svg width="200" height="200"><foreignObject width="200" height="200">` +
		`<svg style="width:40px;height:40px"><foreignObject width="10" height="10"><p>inner</p></foreignObject></svg></foreignObject></svg>` + "\n"
}

// stressSVGForeignMarkers returns a page whose path places a marker
// holding a foreign object of 300 words at 20,000 vertices.
func stressSVGForeignMarkers() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><p>Markers of HTML.</p><svg width="400" height="400"><defs><marker id="m" markerWidth="10" markerHeight="10">` +
		`<foreignObject width="10" height="10"><div>` + strings.Repeat("word ", 300) + `</div></foreignObject></marker></defs><path d="M0 0`)
	for i := range 20_000 {
		fmt.Fprintf(&b, " L%d 0", i%400)
	}
	b.WriteString(`" stroke="black" marker-mid="url(#m)"/></svg>` + "\n")
	return b.String()
}

// stressSVGStyles returns a page of 700 inline drawings, each with a style
// element of 20,000 bytes that styles every drawing.
func stressSVGStyles() string {
	one := `<svg width="10" height="10"><style>rect { fill: red } /*` + strings.Repeat("x", 20_000) + `*/</style><rect width="5" height="5"/></svg>`
	return `<!doctype html><p>Drawings sharing their styles.</p>` + strings.Repeat(one, 700) + "\n"
}

// writeStressPictureDecoders writes a page of pictures whose decoders hold
// more than the picture while they decode, sized by headers the bytes do
// not justify: a progressive JPEG turned by its EXIF orientation that
// claims 4,000 by 4,000 pixels and ends after its first scan's header,
// whose coefficients take 12 bytes a pixel; a TIFF of 100 by 100 pixels
// whose PackBits strip of 2 MiB unpacks to 128 MiB; and a 16-bit RGB PNG
// wider than the page, which the page lays out twice.
func writeStressPictureDecoders(dir string) error {
	jpg := imagetest.JPEG(image.NewNRGBA(image.Rect(0, 0, 16, 16)), imagetest.JPEGOptions{Components: 3, Progressive: true, EXIF: imagetest.EXIF(imagetest.EXIFOptions{Orientation: 6})})
	sof := bytes.Index(jpg, []byte{0xFF, 0xC2})
	sos := bytes.Index(jpg, []byte{0xFF, 0xDA})
	if sof < 0 || sos < sof {
		return fmt.Errorf("the progressive JPEG has no frame or scan")
	}
	// The frame header's height and width (ITU-T T.81, B.2.2).
	binary.BigEndian.PutUint16(jpg[sof+5:], 4000)
	binary.BigEndian.PutUint16(jpg[sof+7:], 4000)
	scanEnd := sos + 2 + int(binary.BigEndian.Uint16(jpg[sos+2:]))
	cut := append(slices.Clip(jpg[:scanEnd]), 0xFF, 0xD9)
	wide := image.NewNRGBA64(image.Rect(0, 0, 2000, 1500))
	for i := range wide.Pix {
		wide.Pix[i] = byte(i * 7 % 251) //nolint:gosec // below 251
	}
	var png16 bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&png16, wide); err != nil {
		return err
	}
	for name, data := range map[string][]byte{"cut.jpg": cut, "packbits.tif": packBitsBombTIFF(2 << 20), "wide16.png": png16.Bytes()} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil { //nolint:gosec // testdata is world-readable
			return err
		}
	}
	page := `<!doctype html><html><body><p>Pictures whose decoders hold more than their pixels.</p>` +
		`<p><img src="cut.jpg" style="width:200px"></p><p><img src="packbits.tif" style="width:200px"></p><p><img src="wide16.png"></p></body></html>` + "\n"
	return os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o644) //nolint:gosec // testdata is world-readable
}
