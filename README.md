# litho

Pure-Go PDF Conforming Processor for ISO 32000 (PDF 1.4 through 2.0). It extracts text and structured content, validates against PDF/A, PDF/UA, WTPDF, Factur-X and ZUGFeRD, repairs non-conformant files, edits, renders, encrypts and signs them, and converts text, web and office documents to PDF, with no C dependencies.

> [!NOTE]
> litho powers the PDF operations of [Gotenberg](https://github.com/gotenberg/gotenberg) 9. Its API is pre-1.0 and may change between releases.

## Install

```bash
go get github.com/gotenberg/litho
```

Go 1.27.3+. No CGO.

## Quick start

```go
r, err := pdf.OpenFile(ctx, "input.pdf")
if err != nil {
	log.Fatal(err)
}
defer r.Close()

violations, err := r.ValidatePDFAReport(ctx, models.PDFA2b)
```

Convert a document, here a DOCX file, with the fonts of a directory:

```go
in, err := os.Open("report.docx")
if err != nil {
	log.Fatal(err)
}
defer in.Close()
out, err := os.Create("report.pdf")
if err != nil {
	log.Fatal(err)
}
defer out.Close()

report, err := pdf.FromDOCX(in, pdf.WithConvertFontDirs("/usr/share/fonts")).WriteTo(ctx, out)
if err != nil {
	log.Fatal(err)
}
// report.Warnings lists what did not print as the source meant it,
// report.MissingFonts the families no installed face drew.
```

## Features

- **Extract** text with layout inference, positioned text, tables, images decoded to sRGB, annotations, form fields, bookmarks, attachments, and PDF 2.0 data (geospatial, measurements, 3D, formulas).
- **Validate** PDF/A (every part and level), PDF/UA-1 and UA-2, WTPDF 1.0, Factur-X and ZUGFeRD, with the clause, test number and severity of each violation.
- **Remediate** PDF/A, PDF/UA and WTPDF violations, to one profile or to a PDF/A and PDF/UA pair at once, embedding the fonts you supply, behind an integrity check that rolls back a fix that degrades the document.
- **Edit** pages (rotate, delete, insert, split, merge), stamps and watermarks, metadata, form fields, bookmarks and attachments, auto-tagging, redaction, colour conversion and transparency flattening.
- **Render** pages to images, on screen or for print, RGB or CMYK.
- **Convert** plain text, Markdown, HTML with its CSS, DOCX, ODT, XLSX, ODS, CSV, PPTX, ODP and image files to tagged PDF, with no browser and no office suite: one constructor per format with the options of that format alone, as the first stage of a pipeline or several at once, merged. Each format follows the print of its application: Chromium for HTML, Office for the web for DOCX, XLSX and PPTX, LibreOffice for ODT, ODS, ODP and CSV. The output depends on the fonts installed; every conversion reports what it left out or drew differently, and the font families it lacked.
- **Protect** with RC4, AES-128 or AES-256 encryption, and PKCS#7 or PAdES signatures up to B-LTA.
- **Optimize** with object streams, stream deduplication, lossless image recompression and font subsetting.
- **Stay safe** on hostile input: configurable resource limits, no panics, deterministic output.

## Documentation

- [Library reference](https://pkg.go.dev/github.com/gotenberg/litho/pkg/pdf): `Reader` opens and extracts, `Writer` queues edits and writes, `Conversion` lays another format out as a PDF, `Pipeline` chains them.
- [Examples](examples/): runnable programs for common tasks.

## Contributing

- Contributing guide: [CONTRIBUTING.md](CONTRIBUTING.md)
- Bug reports: [GitHub Issues](https://github.com/gotenberg/litho/issues)
- Security vulnerabilities: [SECURITY.md](SECURITY.md)

## License

litho is licensed under the [GNU Affero General Public License v3.0](LICENSE).

[Gotenberg](https://github.com/gotenberg/gotenberg) embeds litho and ships it under the MIT License, as its copyright owner allows. Contributors sign the [Contributor License Agreement](CLA.md), which grants that right for their contributions. Any other use of litho follows the AGPL-3.0.

Three files of the ODT conversion (`tablecalc.go`, `tableformula.go` and `tablenames.go` in `pkg/internal/convert/odt`) are derived in part from [LibreOffice](https://www.libreoffice.org/) and stay under the [Mozilla Public License 2.0](https://www.mozilla.org/MPL/2.0/) wherever litho ships, Gotenberg included: each file states its terms.

## Acknowledgments

litho's text extraction, CMap handling and font resolution draw on Mozilla's [PDF.js](https://github.com/mozilla/pdf.js). Its PDF/A, PDF/UA and WTPDF rule set and clause numbering follow [veraPDF](https://github.com/veraPDF).
