# openxmlsdk corpus fixtures

The Open XML SDK's test documents scored by the `diff` feature (see `FEATURES.md`) against Microsoft Office as Office for the web prints them through Microsoft Graph, as the libreoffice OOXML corpora are. Graph converts no POTX or XLTX template: each is converted as the document PowerPoint or Excel creates from it, its main part's content type rewritten. Office refuses 1 docx it cannot open, and 7 xlsx with nothing to print and 2 over its page limit, which go unscored. The SDK's test data storage holds documents written by Microsoft Office: Office 2007's own templates, documents saved in the ISO 29500 Strict conformance class by Office 2010, and test documents of most WordprocessingML, SpreadsheetML and PresentationML features. Only the lists and the hashes are committed: `make corpus-fetch CORPUS=openxmlsdk` downloads the documents at the commit `OPENXMLSDK_COMMIT` pins, and `make office-references SOURCES=openxmlsdk` builds their references in the testdata.

| Corpus            | Documents | Extensions       |
| ----------------- | --------- | ---------------- |
| `openxmlsdk/docx` | 250       | `.docx`, `.dotx` |
| `openxmlsdk/xlsx` | 63        | `.xlsx`, `.xltx` |
| `openxmlsdk/pptx` | 182       | `.pptx`, `.potx` |

| Path                      | What it holds                                                                                                                    |
| ------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| `<format>/documents.json` | The documents, each `{"id", "path"}`: the ID its path under the test data storage made plain ASCII, the path its path in the SDK |
| `<format>/files.sha256`   | `<sha256>  <path>` for each document, then the SDK's `LICENSE`                                                                   |
| `<format>/manifest.json`  | The corpus manifest; `references.source_pin` names `OPENXMLSDK_COMMIT`                                                           |
| `corpus update`           | `make corpus-update CORPUS=openxmlsdk/<format> CHECKOUT=<dir>`: rewrites the two lists above from a checkout at the pin          |
| `corpus fetch`            | `make corpus-fetch CORPUS=openxmlsdk`: downloads the listed files from GitHub at the pin, hash-checked                           |

## How the documents were chosen

`corpus update` walks `test/DocumentFormat.OpenXml.Tests.Assets/assets/TestDataStorage` and keeps a document of the format's extensions when it is at most 150 KiB, is not under `Robustness/` (malformed on purpose), qualifies as `corpus update` (`cmd/corpus/select_qualify.go`) decides (see `poi/FIXTURES.md`), and its bytes are not those of a document already kept: the storage holds several sets twice. A file name holds spaces and other characters a shell or a form field mangles, so its ID writes each run of them `_`. The qualifying documents are sorted by ID and the first 250 of each format kept.

The Open XML SDK is under the MIT licence; its test documents are downloaded for testing, never committed.

## Expected text

Seventeen references hold no text, or part of it, or read it one letter a token, where the page shows text. Each keeps, under `options/<fixture ID with / written __>/`, an `options.json` naming `expectedText` and the file `expected-text.txt` it names: the page's text in reading order, written from the source's runs and read against the reference drawn at 72 dpi. `corpus update` rewrites the lists alone and leaves the directory, and a directory that names no listed fixture fails the corpus's load. The `diff` cell scores litho's text against the file and reads the reference for the pages, layout, links and outline alone; the reference is the one built without the file (`FEATURES.md`, "Expected text").

| Fixture                                                                                                   | What the reference does                                                                                                                          |
| --------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `docx` `v2FxTestFiles/ForTestCase/Bug201775_testfile.docx`                                                | Draws the locked canvas, a diagram of 28 labelled boxes, as a picture; holds the paragraphs around it                                            |
| `docx` `v2FxTestFiles/wordprocessing/format/format-font2.docx`                                            | Draws the outline paragraph as outlines, and holds each embossed letter three times, the run and its two copies                                  |
| `pptx` `O14ISOStrict/Graphics/2D_Area-O12-PPT-Charts.pptx`                                                | Draws the turned date labels of the three charts' category axes as outlines                                                                      |
| `pptx` `O14ISOStrict/Graphics/5.9.3.7_unfinished_.pptx`                                                   | Holds `P2` alone of the 3-D turned diagram's text (`P1` to `P5`, `C1` to `C5`), and slide 2's `Blah`                                             |
| `pptx` `v2FxTestFiles/presentation/AutoShapes_3D_Rotation_Parallel_Isometric_Right_Up_.pptx`              | Draws the text of the shapes under a 3-D rotation as a picture; holds the title                                                                  |
| `pptx` `O14ISOStrict/PowerPoint/vertOverflowEllipsis_bodyPrVertOverflow_VertOverflowEllipsis.pptx`        | Holds stacked text one letter a line, cut by an ellipsis; the file ends a line where a column breaks "overflow"                                  |
| `pptx` `v2FxTestFiles/presentation/Text_withExtrusion_100chars*.pptx` (3)                                 | Draws the extruded title and bullets as outlines                                                                                                 |
| `pptx` `v2FxTestFiles/asSources/presentation/Text_withExtrusion_200chars*.pptx` (3)                       | As above                                                                                                                                         |
| `pptx` `v2FxTestFiles/presentation/Text_withEffects_100chars*.pptx` (3), `Text_withEffects_200chars.pptx` | Holds the title; draws the bullets, in capitals (`cap="all"`) with a reflection, as a picture                                                    |
| `xlsx` `O14ISOStrict/Graphics/3DRotation-O12-XL-OartTextEffects.xlsx`                                     | Draws 14 of the 15 `Some Text` shapes, turned in 3-D, as 200 ppi pictures; five cross the page's right edge, so their `Text` shows on page 2 too |

## Dead ends

Four fixtures fail `diff` for a reason no converter faithful to the application's page can act on. Each keeps, under `<format>/options/<fixture ID with / written __>/`, an `options.json` naming `deadEnd`, its kind and a line saying what the reference or the document does: the `diff` cell leaves it unscored with that reason and its scores, counts it in `dead_end`, and fails it once its scores clear the bars (`FEATURES.md`, "Dead ends"). The scores in parentheses are those of litho's conversion against the reference.

| Fixture                                                          | Kind      | What the reference or the document does, and the evidence                                                                                                                                                          |
| ---------------------------------------------------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `docx` `O14ISOStrict/Word/bdr-Text_Border-themeColor-text1.docx` | invisible | One bordered 11-point `x` on an otherwise empty page, its ink within 0.12 point of Word's at 600 dpi (layout 0.534; text 1)                                                                                        |
| `docx` `v2FxTestFiles/wordprocessing/Normalize/sym_sym.docx`     | invisible | Webdings symbols (`w:sym`): Word's text holds their Private Use codes, litho draws the same glyphs with other text (text 0, layout 0.994)                                                                          |
| `docx` `v2FxTestFiles/wordprocessing/Normalize/text_sym.docx`    | invisible | As `sym_sym.docx` (text 0, layout 0.993)                                                                                                                                                                           |
| `docx` `O14ISOStrict/Word/top-Table_Top_Border-sz-255.docx`      | other     | A dashed table border of 31.9 points, `w:sz` 255 where ECMA-376 allows at most 96 (12 points): Word restarts the dashes at each cell and draws the cells' text over them, litho draws one even band (layout 0.706) |
