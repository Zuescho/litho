# litho

Pure-Go PDF library. It converts HTML, Markdown, Office documents, text and images to PDF, with no browser and no office suite. It also reads, validates, repairs, edits, renders, encrypts and signs PDF files, as a Conforming Processor for ISO 32000 (PDF 1.4 through 2.0). No C dependencies.

> [!NOTE]
> litho powers the PDF operations of [Gotenberg](https://github.com/gotenberg/gotenberg) 9. Its API is pre-1.0 and may change between releases.

## Install

```bash
go get github.com/gotenberg/litho
```

Go 1.27.3+. No CGO.

## Quick start

Convert a document, here a DOCX file:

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

report, err := pdf.FromDOCX(in).WriteTo(ctx, out)
if err != nil {
	log.Fatal(err)
}
// report.Warnings lists what did not print as the source meant it,
// report.MissingFonts the families no installed face drew.
```

Validate a PDF:

```go
r, err := pdf.OpenFile(ctx, "input.pdf")
if err != nil {
	log.Fatal(err)
}
defer r.Close()

violations, err := r.ValidatePDFAReport(ctx, models.PDFA2b)
```

## Conversions

| Source                               | Constructors                       | Follows the print of |
| ------------------------------------ | ---------------------------------- | -------------------- |
| HTML with its CSS, Markdown          | `FromHTML`, `FromMarkdown`         | Chromium             |
| Word, Excel, PowerPoint (OOXML)      | `FromDOCX`, `FromXLSX`, `FromPPTX` | Office for the web   |
| Writer, Calc, Impress (OpenDocument) | `FromODT`, `FromODS`, `FromODP`    | LibreOffice          |
| CSV                                  | `FromCSV`                          | LibreOffice          |
| Plain text                           | `FromText`                         |                      |
| Images and SVG                       | `FromImage`                        |                      |

- The output is a tagged PDF. PDF/A and PDF/UA conformance comes from a remediation stage after the conversion.
- Text is drawn in the fonts installed, or in those of the directories you name. Install the fonts your documents use.
- No script runs in an HTML document.
- The legacy `.doc`, `.xls` and `.ppt` formats and RTF are not read.

## Features

- **Convert** text, web and office documents and images to tagged PDF: one constructor per format with the options of that format alone, as the first stage of a pipeline or several at once, merged. Every conversion reports what it left out or drew differently, and the font families it lacked.
- **Extract** text with layout inference, positioned text, tables, images decoded to sRGB, annotations, form fields, bookmarks, attachments, and PDF 2.0 data (geospatial, measurements, 3D, formulas).
- **Validate** PDF/A (every part and level), PDF/UA-1 and UA-2, WTPDF 1.0, Factur-X and ZUGFeRD, with the clause, test number and severity of each violation.
- **Remediate** PDF/A, PDF/UA and WTPDF violations, to one profile or to a PDF/A and PDF/UA pair at once, embedding the fonts you supply, behind an integrity check that rolls back a fix that degrades the document.
- **Edit** pages (rotate, delete, insert, split, merge), stamps and watermarks, metadata, form fields, bookmarks and attachments, auto-tagging, redaction, colour conversion and transparency flattening.
- **Render** pages to images, on screen or for print, RGB or CMYK.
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
