# libreoffice/docx corpus fixtures

DOCX documents scored by the `diff` feature (see `FEATURES.md`) against Microsoft Word as Office for the web prints them through Microsoft Graph (see `cmd/corpus/msgraph.go`); each reference records the day it was built, since the service has no version to pin. The ODF and CSV corpora, which point here for how they work, are scored against LibreOffice as Gotenberg's LibreOffice route prints them: the image `GOTENBERG_IMAGE` in `corpus/versions.env` pins (`gotenberg/gotenberg:9.4.1`, LibreOffice 26.8.2.2), route `/forms/libreoffice/convert`. A selection of LibreOffice's Writer test documents at the commit `LIBREOFFICE_CORE_COMMIT` pins, of which only the list and the hashes are committed; the references are built by `corpus references` into the testdata and never committed.

| Path                | What it holds                                                                                                                                                              |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `documents.json`    | The 350 LibreOffice test documents, each by its ID, `<dir>/<file>.docx` (`ooxmlexport/tdf123.docx`)                                                                        |
| `files.sha256`      | Every fetched file, `<sha256>  <path in LibreOffice core>`: the 350 documents and `COPYING.MPL`                                                                            |
| `corpus update`     | Selects the documents from a LibreOffice core checkout and writes the two files above                                                                                      |
| `corpus fetch`      | `make corpus-fetch CORPUS=libreoffice/docx`: downloads each listed file at the pinned commit into `testdata/libreoffice/docx/sources/`, refusing one whose hash differs    |
| `corpus references` | `make corpus-references CORPUS=libreoffice/docx`: converts every source through Microsoft Graph into `testdata/libreoffice/docx/references/<name>.pdf` and `manifest.json` |

A source's reference is named by its ID with `/` written `__`: `ooxmlexport__tdf123.docx.pdf`.

## Provisioning

```bash
make corpus CORPUS=libreoffice/docx FEATURE=diff # every missing step, then the score
```

`make corpus-prepare CORPUS=libreoffice/docx` runs the steps alone: `corpus-fetch` downloads the documents and the fixture fonts, hash-checked; `corpus-references` converts them through Microsoft Graph, with the access token Graph Explorer shows in `LITHO_CORPUS_MSGRAPH_TOKEN` (`FIXTURES=a__b.ext` rebuilds some) (the ODF and CSV corpora with the pinned image, in Docker); `corpus-goldens` derives the diff goldens in the corpus image.

`corpus references` records, per reference, the image (`microsoft-graph` and the day for a Microsoft reference), the pin the documents come from and the SHA-256 of the source, of its `options.json` and of the PDF, and lists the sources the converter refused under `failed`. A source refused from the same source and options is refused again on every build: the cell leaves it unscored and names it with the converter's answer. Before scoring, the cell checks every fixture against that record and refuses the run, naming `make corpus-references CORPUS=libreoffice/docx`, when a reference was built from another pin, from a source or options that changed since, or is missing; and, naming the directories to remove and re-provision, when the provisioned `pdfs/` the goldens were made from are not those references. The goldens are drawn without annotations (`pdftoppm -hide-annotations`), and litho's pages too: LibreOffice exports comments as notes without an appearance, whose icon is the viewer's own, and form fields with appearances in fonts it does not embed. The text goldens never held them.

## How the documents were chosen

`corpus update` reads LibreOffice core's `sw/qa/extras/ooxmlexport/data`, `sw/qa/extras/ooxmlimport/data` and `sw/qa/extras/layout/data` at the pinned commit (the commit of the `libreoffice-26.8.2.2` tag, the release the image runs) and keeps a `.docx` when:

- it is at most 150 KiB;
- its name is plain ASCII (letters, digits, dot, underscore, hyphen), so every shell and form field carries it intact;
- it is a zip package holding `word/document.xml`, and none of `word/embeddings/`, `word/charts/`, `word/diagrams/`, `word/activeX/`, a `vbaProject.bin`, or an EMF, WMF, SVM or TIFF picture: embedded objects, charts, SmartArt, ActiveX controls, macros and the picture formats litho does not decode are out of scope;
- the route converts it: `math-malformed_xml.docx` (malformed on purpose, answered 400) is left out by name.

The candidates of each directory are sorted by name and the first ones kept, up to its cap:

| Directory     | Documents | Qualifying | Cap |
| ------------- | --------- | ---------- | --- |
| `ooxmlexport` | 1348      | 1222       | 250 |
| `ooxmlimport` | 161       | 142        | 60  |
| `layout`      | 107       | 74         | 40  |
| Total         | 1616      | 1438       | 350 |

LibreOffice's test documents are under the Mozilla Public License 2.0 (some also under the LGPL 3.0 or later, `COPYING.MPL` is fetched beside them): they are downloaded for testing and never committed or redistributed.

## Fonts

The cell converts with the fixture fonts `corpus fetch --corpus=fonts` installs, the font files of the Gotenberg image, with `caladea` and `corefonts` before and after them (see `corpus/fonts/FIXTURES.md`): Carlito and Caladea for Calibri and Cambria, Liberation for Arial, Times New Roman and Courier New, DejaVu, Noto Sans and Serif CJK, Noto Core (Noto Sans and Noto Serif, which draw a sans or a serif family the image does not install, and the script families), URW base 35 (C059, Nimbus), Noto Color Emoji, which litho does not draw, and OpenSymbol (LibreOffice's bullet and symbol font). Of the committed sources, `contract` draws its list bullets in OpenSymbol, and `i18n` draws some characters in Noto Serif and its emoji in Noto Color Emoji; of the 350 fetched references, 15 draw Noto Sans, 21 Noto Serif, 9 OpenSymbol, 3 a URW face and 1 Noto Serif CJK. The standard 14 fonts the form fields' appearances name (Times-Roman, Helvetica, unembedded) are never drawn: the annotations are left out.

## How the rig was proven

With LibreOffice's references, before Microsoft's replaced them on 2026-11-11, each reference handed to the cell as litho's conversion, scored against the goldens made from it, passes on 348 of 360 documents. Pages, links and outline score 1 on all; text F1 is below 1 on 13, where litho's text extraction and PDF.js split words apart (`i18n`'s Thai and Devanagari at 0.786, `dkvert.docx`'s vertical text and `layout/tdf137025.docx` at 0); layout averages 0.966 and falls below 0.75 on 4, where litho draws hairlines and shapes otherwise than poppler (`ooxmlexport/fdo67737.docx` at 0.32); strict fails on 1. `TestDiffFeature_OfficeReferencesScoreOneAgainstTheirGoldens` checked the gotenberg corpus's sources so on every run; it now checks the litho Office corpora. The counts cover this corpus and the gotenberg/docx corpus, removed on 2026-11-09, together.

## Refused by Microsoft

9 of the 350: Word for the web cannot open them (`WordCantOpenDocument`), LibreOffice bug reports whose files are malformed on purpose. They have no reference and are not scored.

## Disagreements with LibreOffice's references

Recorded while LibreOffice built this corpus's references, until 2026-11-11: they describe LibreOffice's output and litho's, not Microsoft's.

- `ooxmlexport/fdo59638.docx`: LibreOffice keeps the Symbol font's private-use bullet U+F0B7 in its text layer; litho maps it to the bullet it stands for, U+2022, so the text is searchable.
- `ooxmlimport/numbering-circle.docx`: LibreOffice's text layer reads the circled list number as ".①" because of its bidi ordering; litho reads "①.".
- Content controls (`ooxmlexport/2-id.docx`, `date-control.docx`, `Cool15788_symbolContentControl.docx`, `cell-sdt-redline.docx`, `author-property.docx`, `content-control-shape.docx`, `FDO76312.docx`, `ShapeOverlappingWithSdt.docx`, `content-control-grab-bag.docx`, `customxml-two-data-stores.docx`, `dml-charheight-default.docx`, `dml-groupshape-sdt.docx`, `groupshape-relsize.docx`, `n820504.docx`, and `dkvert.docx` among its other misses): LibreOffice exports a `w:sdt` as a PDF form field, so its text is a widget's value and not page text, and the reference's extracted text is empty where litho prints the control's content in the page; the widget's appearance is drawn in Times, so the layout of those pages differs too. The text F1 of those pages cannot match. Writing form fields for content controls would be a feature of its own, not taken.
- `tdf139336_ColumnsWithFootnoteDoNotOccupyEntirePage.docx`: LibreOffice prints two pages, moving the last section's second column to page 2 although page 1 has room for it; litho balances the columns on page 1 with the ten footnotes under them. The sections carry no setting that asks for the move.
- `ooxmlexport/del-then-format.docx`: LibreOffice prints the deleted run "BBB" because a formatting change is stacked on the deletion; litho drops deleted text as a printed document does.
- `ooxmlimport/n751077.docx`: LibreOffice prints the second text box of a page-anchored group on a page of its own although the group's geometry fits the first page; litho keeps the group on its anchor page, as the engine places every page-anchored box.

## Expected text

Four references hold no text, or part of it, where the page shows text: Office for the web draws the text as outlines or a picture. Each keeps, under `options/<fixture ID with / written __>/`, an `options.json` naming `expectedText` and the file `expected-text.txt` it names: the page's text in reading order, written from the source's runs and read against the reference drawn at 72 dpi. `corpus update` rewrites the lists alone and leaves the directory, and a directory that names no listed fixture fails the corpus's load. The `diff` cell scores litho's text against the file and reads the reference for the pages, layout, links and outline alone; the reference is the one built without the file (`FEATURES.md`, "Expected text").

| Fixture                                    | What the reference does                                                                                      |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------ |
| `ooxmlexport/fdo73247.docx`                | Draws a turned text box with a reflection as a picture                                                       |
| `ooxmlexport/fdo76249.docx`                | Draws the locked canvas, its two words included, as a picture                                                |
| `ooxmlexport/TextEffects_TextFill.docx`    | Holds `TextFill:` and `GradientFill`; draws `SolidFill` as outlines. `NoFill` prints nothing and is left out |
| `ooxmlexport/TextEffects_TextOutline.docx` | Holds `NoLine`; draws the gradient and solid outlined runs as paths                                          |

## Dead ends

Seven fixtures fail `diff` for a reason no converter faithful to the application's page can act on. Each keeps, under `options/<fixture ID with / written __>/`, an `options.json` naming `deadEnd`, its kind and a line saying what the reference or the document does: the `diff` cell leaves it unscored with that reason and its scores, counts it in `dead_end`, and fails it once its scores clear the bars (`FEATURES.md`, "Dead ends"). The scores in parentheses are those of litho's conversion against the reference.

| Fixture                                | Kind      | What the reference or the document does, and the evidence                                                                                                                                                                                                                                                                                                                                                                                             |
| -------------------------------------- | --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `ooxmlexport/dkvert.docx`              | rig       | Both sides fill the shape with Word's dark vertical pattern, with the same paths, colours and pitch; the rig's renderer draws Word's tiling pattern otherwise (layout 0.657)                                                                                                                                                                                                                                                                          |
| `ooxmlexport/dont-add-new-styles.docx` | invisible | Word writes the label `1.1.1.` from 108.05 to 132.82 points, 0.36 point narrower than its face's advances, a space glyph, and the text from 133.3; litho's label ends 0.07 point before its text, so every extractor reads the space litho would write there as overprinted and joins `1.1.1.<Style3>`. Keeping a space that ends a marked-content sequence frees it and reads six PDF.js text fixtures otherwise (text 0.727, layout 0.95, strict 1) |
| `ooxmlexport/fdo64350.docx`            | invisible | A dashed red page border with a shadow, 24 points from the page's edges, and no other ink: at 400 dpi both draw the same 282 dashes at the same pitch on each side, Word's half a point (3 pixels) inside litho's (layout 0.553; text 1)                                                                                                                                                                                                              |
| `ooxmlexport/fdo77117.docx`            | rig       | Word fills a 0.25-point arrowed line as a polygon where litho strokes it, a pixel's width on a near-empty page (layout 0.603)                                                                                                                                                                                                                                                                                                                         |
| `ooxmlimport/WordArt.docx`             | font      | VML WordArt in Arial Black, which the reference writes as outlines, so the face check never reads the face; litho draws the same arch in a fallback face (layout 0)                                                                                                                                                                                                                                                                                   |
| `ooxmlimport/tdf103664.docx`           | invisible | A Wingdings check mark (`w:sym`): Word's text reads `✓`, litho draws the same glyph with no text (text 0, layout 0.868)                                                                                                                                                                                                                                                                                                                               |
| `ooxmlimport/tdf108849.docx`           | malformed | The body ends with two `w:sectPr` of contradicting page sizes after a paragraph's own (pages 0.5)                                                                                                                                                                                                                                                                                                                                                     |
