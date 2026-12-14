# libreoffice/xlsx corpus fixtures

SpreadsheetML workbooks scored by the `diff` feature (see `FEATURES.md`) against Microsoft Excel as Office for the web prints them through Microsoft Graph (see `cmd/corpus/msgraph.go`); each reference records the day it was built, since the service has no version to pin. A sheet with no `pageSetup` is given one naming Letter before the upload: Excel for the web prints such a sheet on the paper of the account's region, not on the Letter default litho, LibreOffice and a US Excel use. A selection of LibreOffice's Calc and chart test workbooks at the commit `LIBREOFFICE_CORE_COMMIT` pins, of which only the list and the hashes are committed; the references are built by `corpus references` into the testdata and never committed. The corpus works as the libreoffice/docx corpus does, and its `FIXTURES.md` documents the reference checks and the drawing without annotations, which apply here with `xlsx` for `docx`; this file documents the spreadsheet options the ods and csv corpora share.

| Path                | What it holds                                                                                                                                                              |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `documents.json`    | The 280 LibreOffice test workbooks, each by its ID, `<module>/<file>.xlsx` (`sc/tdf123.xlsx`, `chart2/tdf456.xlsx`)                                                        |
| `files.sha256`      | Every fetched file, `<sha256>  <path in LibreOffice core>`: the 280 workbooks and `COPYING.MPL`                                                                            |
| `corpus update`     | Selects the workbooks from a LibreOffice core checkout and writes the two files above                                                                                      |
| `corpus fetch`      | `make corpus-fetch CORPUS=libreoffice/xlsx`: downloads each listed file at the pinned commit into `testdata/libreoffice/xlsx/sources/`, refusing one whose hash differs    |
| `corpus references` | `make corpus-references CORPUS=libreoffice/xlsx`: converts every source through Microsoft Graph into `testdata/libreoffice/xlsx/references/<name>.pdf` and `manifest.json` |

A fetched workbook's ID names the module whose tests it comes from: `sc/<file>` is `sc/qa/unit/data/xlsx/<file>`, `chart2/<file>` is `chart2/qa/extras/data/xlsx/<file>`. Its reference is named by its ID with `/` written `__`: `sc__tdf123.xlsx.pdf`.

## Provisioning

```bash
make corpus CORPUS=libreoffice/xlsx FEATURE=diff # every missing step, then the score
```

`make corpus-prepare CORPUS=libreoffice/xlsx` runs the steps alone: `corpus-fetch` downloads the documents and the fixture fonts, hash-checked; `corpus-references` converts them through Microsoft Graph, with the access token Graph Explorer shows in `LITHO_CORPUS_MSGRAPH_TOKEN` (`FIXTURES=a__b.ext` rebuilds some); `corpus-goldens` derives the diff goldens in the corpus image.

## How the documents were chosen

`corpus update` reads the `.xlsx` files at the top of LibreOffice core's `sc/qa/unit/data/xlsx` and `chart2/qa/extras/data/xlsx` at the pinned commit (the commit of the `libreoffice-26.8.2.2` tag, the release the image runs) and keeps one when:

- it is at most 150 KiB;
- its name is plain ASCII (letters, digits, dot, underscore, hyphen), so every shell and form field carries it intact;
- it is a zip package holding `xl/workbook.xml`, and none of `xl/embeddings/`, `xl/activeX/`, `xl/vbaProject.bin`, or an EMF, WMF, SVM or TIFF picture: embedded objects, ActiveX controls, macros and the picture formats litho does not decode are out of scope. Charts are kept: the chart2 directory is there for them;
- the route converts it: every candidate did on the first run, so the script's `REFUSED` names none of this corpus.

The candidates of each directory are sorted by name and the first ones kept, up to its cap:

| Directory                    | Workbooks | Qualifying | Cap |
| ---------------------------- | --------- | ---------- | --- |
| `sc/qa/unit/data/xlsx`       | 294       | 279        | 220 |
| `chart2/qa/extras/data/xlsx` | 151       | 147        | 60  |
| Total                        | 445       | 426        | 280 |

`sc/qa/unit/data/xlsx` holds 352 files with its subdirectories (`pass/`, `fail/`, `indeterminate/` and the pivot table, data table, shared formula and track changes tests), which the script does not read.

LibreOffice's test documents are under the Mozilla Public License 2.0 (some also under the LGPL 3.0 or later, `COPYING.MPL` is fetched beside them): they are downloaded for testing and never committed or redistributed.

## Fonts

The cell converts with the fixture fonts `corpus fetch --corpus=fonts` installs, the image's (see the docx corpus's `FIXTURES.md`): Carlito for Calibri, Excel's default (180 of the 285 references draw it), Liberation Sans for Arial and Calc's default (59), Liberation Serif (38), Caladea for Cambria (4), DejaVu and Noto Sans CJK, and Noto Sans: the face the image's fontconfig gives a family it does not install, Tahoma, Century Gothic, Comic Sans MS, Segoe UI and the like, which 27 references draw. OpenSymbol draws 4 (check boxes and bullets), Noto Sans Symbols 2 1 and URW base 35 (P052) 1.

## How the rig was proven

With LibreOffice's references, before Microsoft's replaced them on 2026-11-11, each reference handed to the cell as litho's conversion, scored against the goldens made from it, passes on 258 of 285 workbooks. Pages, links, outline and the strict rule score 1 on all; text F1 is below 1 on 60 and under the bar on 26, where text crosses a page edge or a clipping path, which PDF.js reads and litho's text extraction does not: a chart Calc cuts across two pages (`chart2/column-style.xlsx` at 0.236), a cell overflowing its single page (`budget-single`'s notes at 0.933), rotated cell text (`sc/tdf119292.xlsx` at 0.571). Layout averages 0.968 and falls below 0.9 on 4 (`chart2/chart-hatch-fill.xlsx` at 0.584, a hatch litho draws otherwise than poppler). `TestDiffFeature_OfficeReferencesScoreOneAgainstTheirGoldens` checked the gotenberg corpus's sources so on every run; it now checks the litho Office corpora. The counts cover this corpus and the gotenberg/xlsx corpus, removed on 2026-11-09, together.

## Refused by Microsoft

28 of the 280: 17 have nothing to print (`XLSNothingToPrint`), Excel refusing a PDF rather than writing an empty one, and 11 Excel reads as corrupt (`XLSCorruptFile`). They have no reference and are not scored.

## Disagreements with LibreOffice's references

Recorded while LibreOffice built this corpus's references, until 2026-11-11: they describe LibreOffice's output and litho's, not Microsoft's.

- `sc/pivottable_tabular_mode.xlsx`: LibreOffice applies a date page field's hidden items by their display name, and several timestamps share each name, so which records it keeps depends on the item each name lands on (it shows a total of 13 where Excel shows 9); litho hides every value under a hidden name.
- `sc/pivot_dark1.xlsx`: the pivot output matches LibreOffice's, but "Total Result" crosses a page edge, where PDF.js reads the clipped text and litho's extraction leaves it out.
- `sc/129969-min.xlsx`, `sc/tdf111876.xlsx`, `sc/hyperlink_export.xlsx`: LibreOffice resolves relative hyperlinks against the route's upload directory, so the reference's link targets are `file:///tmp/<uuid>/...` URIs no converter can know; litho keeps the targets the workbook names. Link recall is 0 on each; `hyperlink_export` also prints the resolved paths as cell text.
- `sc/tdf161301.xlsx`: LibreOffice prints 2024-05-28 with the `[$]ggge` era code as "CE784年2月20日", a misread era, and its page count differs; litho prints the date the code asks for.
- `sc/cell-value.xlsx`: a 10,987 pt text overflows over 8 pages in both, but LibreOffice caches the text width in whole pixels at a resolution the page count only hints at, so its last page cuts the text one column earlier than litho's.
- `sc/orderOfCNumFmtElements.xlsx`: its pie charts are 3D, which LibreOffice draws in perspective with their walls and depth; litho draws every chart flat, so the slices sit elsewhere while the labels and legend agree.
- `sc/hyperlinks.xlsx`: an empty sheet holds a hidden VML comment shape 750 pt tall, which LibreOffice counts in the print range and prints as four blank pages after the two of content; litho prints the two pages the cells fill.
- `sc/XlStartupExternal.xlsx`: LibreOffice recalculates a formula over an external `[1]!` defined name on load and prints `Err:509` where Excel cached a value; litho prints the cached value.

## Expected text

Two references hold no text where the page shows it. Each keeps, under `options/<fixture ID with / written __>/`, an `options.json` naming `expectedText` and the file `expected-text.txt` it names: the page's text in reading order, written from the source's runs and read against the reference drawn at 72 dpi. `corpus update` rewrites the lists alone and leaves the directory, and a directory that names no listed fixture fails the corpus's load. The `diff` cell scores litho's text against the file and reads the reference for the pages, layout, links and outline alone; the reference is the one built without the file (`FEATURES.md`, "Expected text").

| Fixture                              | What the reference does                                                                                                                 |
| ------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------- |
| `chart2/chart-text-can-overlap.xlsx` | Draws the chart's turned category labels as outlines; the chart crosses the page edge, so its title and third label print on both pages |
| `sc/tdf142881.xlsx`                  | Draws the text of four shapes turned 45, 135, 225 and 315 degrees as outlines                                                           |

## Dead ends

Five fixtures fail `diff` for a reason no converter faithful to the application's page can act on. Each keeps, under `options/<fixture ID with / written __>/`, an `options.json` naming `deadEnd`, its kind and a line saying what the reference or the document does: the `diff` cell leaves it unscored with that reason and its scores, counts it in `dead_end`, and fails it once its scores clear the bars (`FEATURES.md`, "Dead ends"). The scores in parentheses are those of litho's conversion against the reference.

| Fixture                          | Kind      | What the reference or the document does, and the evidence                                                                                                                                                                                                                                                                                                                  |
| -------------------------------- | --------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `chart2/invertIfNeg_bubble.xlsx` | other     | The bubble series states sizes and no x or y values: Excel draws no bubble and scales the empty axes from -0.2 to 1.4, litho from 0 to 1; only the axis labels differ (text 0.757, layout 0.869)                                                                                                                                                                           |
| `sc/chart_hyperlink.xlsx`        | invisible | Two charts cross a page edge: Excel writes each whole chart on both pages, the value axis labels of the part on the page before at 44.8 points under a clip at the print area, where the page shows none, and its links to a place in the workbook as Excel for the web's URIs (text 0.8, links 0.6, layout passes); litho writes a chart's text on the page that shows it |
| `sc/bnc762542.xlsx`              | invisible | A frame, three swatches with their connector lines and three labels on an otherwise empty A3 page: at 500 dpi each lies within half a point of Excel's (layout 0.742; text 1)                                                                                                                                                                                              |
| `sc/databar.xlsx`                | malformed | The data bars of H3:H6 end at the formula `3*A1+2`, a relative reference, which Excel's dialog refuses for a data bar's threshold: Excel's print reads A1 there as empty and draws the bars of 1 to 4 against a maximum of 2 (probe x14, where `$A$1` reads 1), litho against 5. Page 1 draws alike (page 2 layout 0.507; layout 0.703, text 1)                            |
| `sc/tdf130959.xlsx`              | web       | Excel for the web rewrites the workbook's links to URIs of its own (links 0; text 1, layout 0.999)                                                                                                                                                                                                                                                                         |
