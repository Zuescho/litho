package limits

import (
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/models"
)

// DefaultMaxStreamBytes caps the decoded output of one stream at 256 MiB. It is
// an anti-DoS guard, not spec-mandated: ISO 32000-1, 7.4 puts no bound on a
// filter's output, so a few kilobytes of FlateDecode data can expand into
// gigabytes, and RunLengthDecode repeats one byte up to 128 times for every two
// it reads (7.4.5).
//
// It bounds the output of each FlateDecode, LZWDecode, BrotliDecode,
// RunLengthDecode and CCITTFaxDecode filter in a chain, so the chain's output
// too, and the output of a filter plugin. It bounds a linearization hint stream
// as well (ISO 32000-1, Annex F), which package document decodes with its own
// zlib reader. The image codecs are bounded by the pixel budget instead, see
// [DefaultMaxImagePixels].
//
// 256 MiB leaves about ten times the largest output the capped filters produce
// for real documents.
//
// # Corpus evidence
//
//   - All corpora: the largest FlateDecode, LZWDecode or BrotliDecode output of
//     the 5163 files that open is 26,614,380 bytes (pdfjs images.pdf, one
//     FlateDecode stream).
//   - pdfjs issue17190_1.pdf: the one stream past the cap, a 19522x27655 image
//     of one byte per pixel that reaches 539,880,910 bytes through FlateDecode
//     then RunLengthDecode. Its FlateDecode stage yields 19,201,892 bytes, so
//     the RunLengthDecode stage trips the cap, and the image budget refuses the
//     image before any decode.
//   - pdfjs issue17190.pdf: the largest CCITTFaxDecode output is 69,749,526
//     bytes.
//   - All corpora: 849 files carry a hint stream, and the largest FlateDecode
//     one decodes to 51,715 bytes (pdfjs bug810214.pdf).
const DefaultMaxStreamBytes = 256 << 20

// DefaultMaxImagePixels caps the Width x Height one image may declare before
// litho decodes it at 100 million pixels. It is an anti-DoS guard, not
// spec-mandated: ISO 32000-1, 8.9.5, Table 89 puts no bound on /Width or
// /Height, and a dictionary declaring 100,000 x 100,000 pixels asks for about
// 40 GB. 100 megapixels covers print-resolution photographs, where an 8K
// display holds about 33.
//
// The image decoder reads at most four bytes per pixel of decoded samples, the
// RGBA worst case. The codecs cap what a codestream declares whatever its
// dictionary says, and those caps scale with the budget: see
// [ScaleImageCap].
const DefaultMaxImagePixels = 100_000_000

// DefaultMaxEmbeddedFileBytes caps the decoded embedded PDF PDF/A validation
// opens at 50 MiB. A larger embedded PDF is not validated and raises no
// violation, so a crafted attachment cannot make validation hold a huge
// document in memory and parse it. It is an anti-DoS guard, not
// spec-mandated: ISO 32000-1, 7.11.4 puts no bound on an embedded file stream.
//
// The cap does not spare a large file that is not a PDF: its header decides
// that, and compliance reads only the header to find out.
//
// 50 MiB leaves better than nine times the largest embedded file in real
// documents, and better than sixty times the largest embedded PDF.
//
// # Corpus evidence
//
//   - All corpora: 275 files embed 552 files, the largest 5,599,569 bytes
//     and not a PDF (verapdf PDF_A-4__veraPDF_test_suite_6-3-1-t01-fail-e.pdf
//     and three PDF_A-4e siblings).
//   - facturx xmlrechnung__FX_EN16931_Elektron.pdf,
//     xmlrechnung__FX_XRECHNUNG_Elektron.pdf and
//     v2__correct_intarsys_EN16931_zugferd_2p0_EN16931_Elektron.pdf: the
//     largest embedded PDF, 843,023 bytes.
const DefaultMaxEmbeddedFileBytes = 50 << 20

// DefaultMaxFormDepth caps how many form XObjects nest below the page at 10. A
// form the page paints directly is at depth 1, a form that form paints at depth
// 2, and an annotation's appearance stream counts as a form the page paints.
// It is an anti-DoS guard, not spec-mandated: ISO 32000-1, 8.10 puts no limit
// on nesting, and every level costs work in each walk that reads it.
//
// It bounds the invocation chain only. Every walk breaks a cycle with a visited
// set of its own, since a depth bound survives a cycle without detecting it.
//
// Text extraction, image listing, compliance validation and auto-tagging read
// the same budget, so a form too deep for one of them is too deep for all.
// Compliance also counts a tiling pattern and a Type 3 glyph description as a
// level. Real documents nest far shallower: a form invoking a form is already
// uncommon.
//
// # Corpus evidence
//
//   - All corpora: of the 5157 files whose text extraction runs, 1315 invoke
//     a form and 47 a form inside a form. Outside two veraPDF q/Q nesting
//     fixtures the deepest chain is 4 (pdfjs issue14562.pdf).
//   - All corpora: of the images the 5163 files that open list, 84,304 sit at
//     depth 0, 3,528 at depth 1, 1,398 at depth 2, 61 at depth 3 and 9 at
//     depth 4, so image listing, which read 16 levels, lists the same images
//     under this budget.
//   - verapdf PDF_A-1b__veraPDF_test_suite_6-1-12-t08-pass-c.pdf: the only
//     file the cap cuts short, a chain of 33 forms whose innermost form paints
//     a rectangle and no text. Its sibling pass-a.pdf nests 9 deep.
const DefaultMaxFormDepth = 10

// DefaultMaxCachedObjects is the number of parsed objects a document keeps,
// 50,000: once its cache holds that many, each object it takes replaces one.
// It is an anti-DoS guard, not spec-mandated: the object count comes from the
// file, and a crafted file with millions of objects would otherwise keep every
// one the resolver parsed.
//
// Eviction costs a re-parse, never a wrong answer, so the value only has to
// cover the object table of ordinary documents. Fifty thousand holds every
// object of all but rare outliers, which then evict rather than grow.
//
// # Corpus evidence
//
//   - All corpora: 5162 of the 5163 files that open hold at most 50,000
//     objects, so their cache never evicts. The median holds 20 and the
//     next largest 37,864 (pdfjs issue19281.pdf).
//   - pdfjs bug1978317.pdf: the one file past the cap, 65,563 objects.
const DefaultMaxCachedObjects = 50_000

// DefaultMaxRenderPixels caps the pixels of one rendered page at 50 million.
// It is an anti-DoS guard, not spec-mandated: the page size comes from the
// file (ISO 32000-1, 7.7.3.3, Table 30 lets a box span 14,400 units and
// /UserUnit scale it further) and the resolution from the caller, and the
// renderer holds 16 bytes a pixel for the page and 4 for each clip it keeps,
// so an unchecked product is gigabytes.
//
// It bounds the page and every raster the renderer allocates at its size:
// clip masks and the coverage of a pattern fill. 50 million pixels holds a US
// Letter or A4 page at 600 dpi, 33.7 and 34.8 million, for 800 MB of page
// raster.
const DefaultMaxRenderPixels = 50_000_000

// DefaultMaxConvertInputBytes caps the source one conversion reads at 16 MiB.
// It is an anti-DoS guard, not spec-mandated: a converter holds its whole
// source and the laid-out document in memory, about 50 bytes for each
// character of plain text it draws, within [DefaultMaxConvertMemoryBytes].
// A converter refuses a larger source rather than truncate it.
//
// 16 MiB of plain text fills about 4,200 A4 pages at 12 points, and a long
// novel weighs about 1 MiB, so real documents fit many times over.
//
// # Corpus evidence
//
//   - probe, text: 16 MiB of paragraphs lays out into 4,214 pages.
const DefaultMaxConvertInputBytes = 16 << 20

// DefaultMaxConvertPages caps the pages one conversion lays out at 10,000. It
// is an anti-DoS guard, not spec-mandated: ISO 32000-1 sets no page count, and
// a small source can ask for many pages, a run of form feeds one page per
// byte. A converter fails past it rather than drop pages, but for the
// blank pages of a workbook printed by Excel's rule, which it leaves out
// when they alone carry the workbook past it.
//
// 10,000 pages holds the default input budget laid out at 12 points nearly
// three times over, and a 2,000-page report five times.
const DefaultMaxConvertPages = 10_000

// DefaultMaxConvertMemoryBytes caps the memory one conversion holds, as its
// [Budget] accounts it, at 1 GiB. It is an anti-DoS guard, not
// spec-mandated: a source of a few megabytes can ask for gigabytes, a
// picture header for billions of pixels, a sheet for millions of cells, a
// small package for gigabytes of inflated parts. The account charges each
// of these where the memory is taken, at a cost per unit measured on
// probes, so a conversion past the budget fails before it takes the memory,
// not after minutes of work.
//
// 1 GiB holds every Office, HTML and text document of the corpora many
// times over, and a plain text source at the default input cap. The Go heap
// a conversion adds peaks at about twice the budget, a refused one
// included, and to about three times it, beside up to three times the source
// as it is read.
//
// # Corpus evidence
//
//   - probe, text: 16 MiB of paragraphs, 4,214 pages, peaks at 785 MiB of
//     account and 1.5 GiB of Go heap.
//   - probe, html: 4 MiB of paragraphs peaks at 692 MiB of account and 1.5
//     GiB of Go heap; 16 MiB is refused under a second in, where the
//     conversion without the budget peaked at 7 GiB after 12 seconds.
//   - probe, csv: 1,000,000 cells are refused while read, a fifth of a
//     second in, where they took 2.4 GiB and 62 seconds before.
//   - probe, html: fifty distinct 12-megapixel PNGs, decoded one at a
//     time, peak at 310 MiB of account and 570 MiB of Go heap.
//   - All Office, HTML and text corpora: none of the 2,965 documents is
//     refused.
//   - probe, docx: 150 paragraphs of 1 MiB of text each, a 575 KB
//     package, are refused with the process 1.6 times the budget over its
//     start; 150 bordered inline boxes nested over 20,000 lines of HTML,
//     1.4 times; a report of 48,000 paragraphs, 1.4 times.
//   - probe, pptx: twenty text boxes of 1,000 words filled with a
//     pattern, refused under 256 MiB while their page is written, hold
//     2.35 times the budget of live heap, and the process peaks at 3.2
//     times it over its start.
const DefaultMaxConvertMemoryBytes = 1 << 30

// DefaultMaxConvertOutputBytes caps the PDF one conversion writes at 1
// GiB. It is an anti-DoS guard, not spec-mandated: the memory budget bounds
// what a conversion holds at once, not what it writes, and a conversion
// that writes each page as it is laid out lets its pages go once written.
// A source of a few kilobytes can ask for gigabytes of output: one
// incompressible picture recoloured a thousand times, a drawing repeated
// on ten thousand pages. A converter refuses such a document rather than
// truncate its file.
//
// 1 GiB holds every document of the corpora fifty times over, a workbook
// at the memory budget's default ten times, and an HTML page of
// photographs at the default resource cap of pdf.WithResources three times:
// litho writes a PNG's pixels compressed again without its predictors, so
// a photograph in PNG grows by about a third.
//
// # Corpus evidence
//
//   - All Office, OpenDocument and CSV corpora: the largest of 2,932
//     files is 19.1 MB (litho/docx hostile-check-boxes), the largest
//     honest one 8.5 MB (openxmlsdk/docx column2.docx, 105 times its 80
//     KB source).
//   - probe, html: 23 photographs of 12 megapixels in PNG, the 264 MB
//     the default resource cap reads, write 358 MB; 50 of them in JPEG
//     write 38.8 MB, their files.
//   - probe, csv: 600,000 numbers, the most the default memory budget
//     holds, write 108 MB over 2,182 pages; probe, xlsx: 400,000 write 71
//     MB, and the memory budget refuses 600,000.
//   - probe, pptx: 20 photographs of 12 megapixels in JPEG, 15.5 MB,
//     write 15.5 MB; 8 of 2 megapixels in PNG, 15.3 MB, write 18.3 MB.
//   - probe, pptx: one 1-megapixel noise picture under 200 colour
//     changes, a 3 MB source, writes 600 MB; refused under 64 MiB 0.93
//     seconds in, the conversion returns 1.2 ms after the refusal.
const DefaultMaxConvertOutputBytes = 1 << 30

// MaxConvertPictures caps the distinct pictures one conversion decodes:
// 4,096. It is an anti-DoS guard, not spec-mandated: no format bounds the
// pictures a document holds, and each costs a decode. The memory their
// pixels take is the budget's to bound ([DefaultMaxConvertMemoryBytes]); this
// cap bounds the work. A catalogue of product photographs holds a few
// hundred. A converter leaves the pictures past it out with a warning.
const MaxConvertPictures = 4096

// MaxLoadedFontBytes caps the font programs held loaded at once: 128 MiB.
// It bounds the parsed faces a font index keeps cached, and the programs
// one conversion loads from its own sources (CSS @font-face rules). It is
// an anti-DoS guard, not spec-mandated: a program a small file admits can
// decompress to far more, and a face stays in memory while it is used. A
// Latin face weighs well under 1 MiB and a pan-CJK one about 20 MiB, so
// six pan-CJK faces fit beside the Latin ones.
const MaxLoadedFontBytes = 128 << 20

// MaxGroupDepth caps the groups nested on a page a conversion writes: 24.
// Each group writes one q/Q pair and an image placement one more, and ISO
// 32000-1, Annex C, Table C.1 (and ISO 19005-2, 6.1.13, Table 1) bound q
// nesting at 28, so 24 levels and an image placement stay under it. It
// also bounds the recursion that walks the groups.
const MaxGroupDepth = 24

// MaxSourceGroupDepth caps the groups of a document's own that a converter
// follows (shape groups, nested opacity and clipping): 20, which leaves
// [MaxGroupDepth] room for the groups the converter adds around them (the
// page, a slide's transform, an effect). Deeper groups are left out, or
// painted without their group, with a warning. It is an anti-DoS guard,
// not spec-mandated: real documents nest groups a few levels deep.
const MaxSourceGroupDepth = MaxGroupDepth - 4

// Ceilings bound what a caller may configure. Past its ceiling a budget stops
// being a guard: one operation would hold more memory than a host has, or the
// arithmetic built on the budget would leave the int64 range.
//
// A ceiling that sizes one allocation is also held to [math.MaxInt], so that
// allocation stays indexable by int. On a 64-bit platform that changes
// nothing; on a 32-bit one it lowers the byte ceilings to 2 GiB - 1 and the
// pixel ceilings to the count whose buffer fits.
const (
	// MaxStreamBytesCeiling is 4 GiB, sixteen times the default. One decode
	// holds its whole output in memory, in one []byte.
	MaxStreamBytesCeiling = min(4<<30, math.MaxInt)

	// MaxImagePixelsCeiling is 2^30 pixels. The decoder reads up to four
	// bytes a pixel, so the samples of one image then reach the stream
	// ceiling, and every codec cap [ScaleImageCap] scales stays well
	// inside int64.
	MaxImagePixelsCeiling = min(1<<30, math.MaxInt/4)

	// MaxEmbeddedFileBytesCeiling is 4 GiB, the stream ceiling: an embedded
	// PDF is held whole in memory while it is validated.
	MaxEmbeddedFileBytesCeiling = MaxStreamBytesCeiling

	// MaxFormDepthCeiling is 256, the depth guard of the page tree. Each level
	// costs a few stack frames in every walk that reads it, which keeps the
	// deepest walk far from the goroutine stack limit.
	MaxFormDepthCeiling = 256

	// MaxCachedObjectsCeiling is 8,388,607, the most indirect objects a PDF
	// file holds under ISO 32000-1, Annex C, Table C.1, so a larger cache
	// never fills.
	MaxCachedObjectsCeiling = 8_388_607

	// MaxRenderPixelsCeiling is 2^30 pixels, the image ceiling. The page
	// raster then holds 16 GiB, past what one render can reasonably ask of a
	// host.
	MaxRenderPixelsCeiling = min(1<<30, math.MaxInt/16)

	// MaxConvertInputBytesCeiling is 1 GiB, sixty-four times the default. A
	// conversion holds its source in one []byte and, laid out, some tens of
	// bytes for each of its characters.
	MaxConvertInputBytesCeiling = min(1<<30, math.MaxInt)

	// MaxConvertPagesCeiling is 100,000 pages, the page cap of the
	// composition backend every converter writes through: a document past it
	// cannot be written.
	MaxConvertPagesCeiling = 100_000

	// MaxConvertMemoryBytesCeiling is 64 GiB, sixty-four times the default.
	// The process holds about twice the account, so a larger budget asks
	// more of a host than one conversion should.
	MaxConvertMemoryBytesCeiling = min(64<<30, math.MaxInt)

	// MaxConvertOutputBytesCeiling is 10^10 bytes, the largest file ISO
	// 32000-1, Annex C, Table C.1 allows: a cross-reference entry gives an
	// object's offset in 10 digits (7.5.4). The file is written as it is
	// made, never held in one buffer, so the ceiling does not depend on the
	// width of int.
	MaxConvertOutputBytesCeiling = 10_000_000_000
)

// Default returns every budget at its default.
func Default() models.Limits {
	return models.Limits{
		MaxStreamBytes:       DefaultMaxStreamBytes,
		MaxImagePixels:       DefaultMaxImagePixels,
		MaxEmbeddedFileBytes: DefaultMaxEmbeddedFileBytes,
		MaxFormDepth:         DefaultMaxFormDepth,
		MaxCachedObjects:     DefaultMaxCachedObjects,
		MaxRenderPixels:      DefaultMaxRenderPixels,
		MaxConvertInputBytes: DefaultMaxConvertInputBytes,
		MaxConvertPages:      DefaultMaxConvertPages,

		MaxConvertMemoryBytes: DefaultMaxConvertMemoryBytes,
		MaxConvertOutputBytes: DefaultMaxConvertOutputBytes,
	}
}

// WithDefaults returns l with every zero budget set to its default.
func WithDefaults(l models.Limits) models.Limits {
	d := Default()
	if l.MaxStreamBytes == 0 {
		l.MaxStreamBytes = d.MaxStreamBytes
	}
	if l.MaxImagePixels == 0 {
		l.MaxImagePixels = d.MaxImagePixels
	}
	if l.MaxEmbeddedFileBytes == 0 {
		l.MaxEmbeddedFileBytes = d.MaxEmbeddedFileBytes
	}
	if l.MaxFormDepth == 0 {
		l.MaxFormDepth = d.MaxFormDepth
	}
	if l.MaxCachedObjects == 0 {
		l.MaxCachedObjects = d.MaxCachedObjects
	}
	if l.MaxRenderPixels == 0 {
		l.MaxRenderPixels = d.MaxRenderPixels
	}
	if l.MaxConvertInputBytes == 0 {
		l.MaxConvertInputBytes = d.MaxConvertInputBytes
	}
	if l.MaxConvertPages == 0 {
		l.MaxConvertPages = d.MaxConvertPages
	}
	if l.MaxConvertMemoryBytes == 0 {
		l.MaxConvertMemoryBytes = d.MaxConvertMemoryBytes
	}
	if l.MaxConvertOutputBytes == 0 {
		l.MaxConvertOutputBytes = d.MaxConvertOutputBytes
	}
	return l
}

// Validate reports the first budget that is negative or above its ceiling, as
// an error wrapping [ErrInvalid]. A zero budget is valid: it stands for its
// default.
func Validate(l models.Limits) error {
	for _, b := range []struct {
		name           string
		value, ceiling int64
	}{
		{"MaxStreamBytes", l.MaxStreamBytes, MaxStreamBytesCeiling},
		{"MaxImagePixels", l.MaxImagePixels, MaxImagePixelsCeiling},
		{"MaxEmbeddedFileBytes", l.MaxEmbeddedFileBytes, MaxEmbeddedFileBytesCeiling},
		{"MaxFormDepth", int64(l.MaxFormDepth), MaxFormDepthCeiling},
		{"MaxCachedObjects", int64(l.MaxCachedObjects), MaxCachedObjectsCeiling},
		{"MaxRenderPixels", l.MaxRenderPixels, MaxRenderPixelsCeiling},
		{"MaxConvertInputBytes", l.MaxConvertInputBytes, MaxConvertInputBytesCeiling},
		{"MaxConvertPages", int64(l.MaxConvertPages), MaxConvertPagesCeiling},
		{"MaxConvertMemoryBytes", l.MaxConvertMemoryBytes, MaxConvertMemoryBytesCeiling},
		{"MaxConvertOutputBytes", l.MaxConvertOutputBytes, MaxConvertOutputBytesCeiling},
	} {
		if b.value < 0 {
			return fmt.Errorf("%w: %s is %d, below zero", ErrInvalid, b.name, b.value)
		}
		if b.value > b.ceiling {
			return fmt.Errorf("%w: %s is %d, above its ceiling of %d", ErrInvalid, b.name, b.value, b.ceiling)
		}
	}
	return nil
}

// ScaleImageCap returns base, a codec's pixel or sample cap under the default
// image budget, scaled by MaxImagePixels over [DefaultMaxImagePixels], and
// never below 1. A zero MaxImagePixels reads as its default, so the default
// configuration returns base exactly and every codec admits the images its
// base cap admits, while a raised or lowered budget moves each codec cap with
// it. The product stays within int64 for any base up to 2^32, the codec caps
// being 4 x 10^8 samples at most, under [MaxImagePixelsCeiling].
func ScaleImageCap(l models.Limits, base int64) int64 {
	pixels := WithDefaults(l).MaxImagePixels
	return max(base*pixels/DefaultMaxImagePixels, 1)
}

// pageContentShare divides the stream budget into the page content bound:
// [MaxPageContentBytes] is MaxStreamBytes over it. That function says why
// a page gets a quarter.
const pageContentShare = 4

// MaxPageContentBytes returns the bound on the decoded content one page, or one
// form XObject, accumulates across its /Contents array: a quarter of
// MaxStreamBytes and never below 1, so 64 MiB under the default budget. It is
// an anti-DoS guard, not spec-mandated.
//
// ISO 32000-1, 7.7.3.3 lets a page split its content across an array of
// streams, and MaxStreamBytes bounds each part but not their sum: a page can
// name thousands of stream objects, and without this bound the accumulated
// buffer grows with the file's object count rather than with anything the page
// could draw. Every reader of page content's operators applies this one bound
// (text extraction, compliance, remediation, auto-tagging and redaction), and
// the redaction scan applies it to each stream it reads, so no reader refuses
// a page another reads. A page drawn as a form XObject, by stamping and
// composing, parses no operator: past this bound its form is read from the
// source when it is written, and only MaxStreamBytes, the bound of the one
// stream the form is, refuses it.
//
// It moves with MaxStreamBytes: a caller that raises the stream budget to read
// a heavy page reads it whole, and one that lowers the budget bounds pages too.
// It is a quarter of the budget, not the whole of it, because a page is held
// twice over, as bytes and then as the operators parsed from them, which retain
// several times the bytes: about three and a half on the largest page
// measured, up to ten on a page of short operators. A page at a quarter of the
// budget holds between one and three stream budgets once parsed, where a page
// as large as the budget would hold over four.
//
// # Corpus evidence
//
//   - All corpora: the largest real page found across all of them is page 1 of
//     pdfjs issue21089.pdf, at 27.51 MB of decoded content in a 12.11 MB file,
//     so the default leaves better than twice its size.
//   - pdfjs issue21089.pdf: page 1 decodes to 28,846,545 bytes across 55
//     streams and parses into 608,043 operators that retain 3.4 bytes per
//     content byte.
//   - govdocs/pdf: eight pages of text retain 7.3 bytes per content byte;
//     pdfjs pdf.pdf: eight pages about 10; a single text stream of 540 KB
//     5.5.
//   - pdfjs issue21089.pdf: page 1 comes within 16% of a 32 MB bound.
func MaxPageContentBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/pageContentShare, 1)
}

// formTextShare divides the stream budget into the bound on the text a listing
// of the interactive form holds: [MaxFormTextBytes] is MaxStreamBytes over it.
// That function says why the listing gets a sixteenth.
const formTextShare = 16

// MaxFormTextBytes returns the bound on the text one listing of a document's
// interactive form makes: a sixteenth of MaxStreamBytes and never below 1, so
// 16 MiB under the default budget. It is an anti-DoS guard, not
// spec-mandated.
//
// The text is what the walk of the field tree decodes and builds: partial and
// fully qualified names, values, calculate scripts, and each option, selection
// and appearance state a field reports, each with the few bytes of the entry
// that holds it. Several of those multiply what the file holds: a fully
// qualified name repeats its parent's at every kid (ISO 32000-1, 12.7.3.2), and
// a field reports the /Opt and /V it inherits, so a parent of a long name or
// a long option list with many named kids makes text the size of the
// parent times the kids. The walk's count of fields bounds how many entries it
// makes, not how long each is.
//
// It moves with MaxStreamBytes, which bounds each stream a value or a script
// decodes from, so a caller that raises it to read a heavy document lists its
// form too. A sixteenth, because the walk holds each name again as the key of
// the maps that index it, and the caller then holds the result: the text stays
// a small part of what the stream budget lets one decode hold.
//
// # Corpus evidence
//
//   - All corpora: the listing that makes the most text, pdfjs
//     issue18801.pdf, makes 89,741 bytes over 943 fields, so the default
//     leaves 187 times its size.
//   - probe, pdf: a parent named 100 KB over 1,000 kids (130 KB) made 100 MiB
//     of names; bounded, the walk stops at the 166th field, holding 17 MiB.
func MaxFormTextBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/formTextShare, 1)
}

// MaxObjStmCacheBytes returns the bound on the decoded object-stream bytes a
// document keeps cached: MaxStreamBytes itself, so 256 MiB under the default
// budget. It is an anti-DoS guard, not spec-mandated: a crafted file can pack
// many large object streams (ISO 32000-1, 7.5.7), so the cache empties rather
// than grows without bound.
//
// It equals the stream budget because that budget bounds each object stream the
// cache holds. Every object stream that decodes then fits, and the cache never
// holds more than one worst-case decode. A bound below the budget would leave
// the streams between the two uncached, so each object read from one decodes
// the whole stream again. A bound above it would let the cache outgrow what the
// caller allowed one decode.
func MaxObjStmCacheBytes(l models.Limits) int64 {
	return WithDefaults(l).MaxStreamBytes
}

// fontProgCacheShare divides the stream budget into the font-program cache
// bound: [MaxFontProgCacheBytes] is MaxStreamBytes over it. That method
// says why the cache gets a quarter.
const fontProgCacheShare = 4

// MaxFontProgCacheBytes returns the bound on the decoded font programs a
// document keeps cached: a quarter of MaxStreamBytes and never below 1, so 64
// MiB under the default budget. It is an anti-DoS guard, not spec-mandated: a
// crafted file can embed many large font programs (ISO 32000-1, 9.9), so the
// cache empties rather than grows without bound. A program larger than the
// bound is not cached and is decoded again at each use, which costs time,
// never a wrong answer.
//
// It moves with MaxStreamBytes, which bounds each program the cache holds: a
// caller that raises the budget to read a document of heavy fonts caches them
// too, and one that lowers it shrinks the cache. It is a quarter of the
// budget, not the whole of it as the object-stream cache is, because the
// default is then 64 MiB, well over the fonts of the heaviest real
// document, and the document's caches together stay within a small
// multiple of one budget.
//
// # Corpus evidence
//
//   - All corpora: of the 2129 documents that embed any font program, the
//     heaviest embeds 18.4 MB of them, so 64 MiB leaves better than 3x
//     headroom.
func MaxFontProgCacheBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/fontProgCacheShare, 1)
}

// colorCacheShare divides the stream budget into the colour-transform cache
// bound: [MaxColorCacheBytes] is MaxStreamBytes over it. That method
// says why the cache gets a quarter.
const colorCacheShare = 4

// MaxColorCacheBytes returns the bound on the colour transforms a document
// keeps cached, built from its ICC profile streams: a quarter of
// MaxStreamBytes and never below 1, so 64 MiB under the default budget. It is
// an anti-DoS guard, not spec-mandated: a crafted file can declare many
// ICCBased colour spaces (ISO 32000-1, 8.6.5.5) whose profiles carry large
// lookup tables, so the cache empties rather than grows without bound. A
// transform larger than the bound is not cached and is built again at each
// use, which costs time, never a wrong answer.
//
// It moves with MaxStreamBytes, which bounds each profile stream a transform
// is built from: a caller that raises the budget to read a document of heavy
// profiles caches their transforms too, and one that lowers it shrinks the
// cache. It is a quarter of the budget, as the font-program cache is, which
// makes the default 64 MiB. The densest lookup table in common use, 33
// points over four inputs, builds a transform of about 29 MB, and a
// document rarely holds more than one or two profiles.
func MaxColorCacheBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/colorCacheShare, 1)
}

// formCacheShare divides the stream budget into the form content cache bound:
// [MaxFormCacheBytes] is MaxStreamBytes over it. That function says why
// the cache gets a quarter.
const formCacheShare = 4

// MaxFormCacheBytes returns the bound on the parsed form XObject content a
// document keeps cached, counted in the bytes the parsed operators retain: a
// quarter of MaxStreamBytes and never below 1, so 64 MiB under the default
// budget. It is an anti-DoS guard, not spec-mandated: a crafted file can
// define many large form XObjects (ISO 32000-1, 8.10), so the cache empties
// rather than grows without bound. A form larger than the bound is not cached
// and is parsed again at each use, which costs time, never a wrong answer.
//
// It moves with MaxStreamBytes, which bounds the content of each form the
// cache holds: a caller that raises the budget to read a document of heavy
// forms caches them too, and one that lowers it shrinks the cache. It is a
// quarter of the budget, as the font-program and colour-transform caches are,
// so the document's caches together stay within a small multiple of one
// budget. Parsed operators retain between three and ten times the content
// bytes they were read from (see [MaxPageContentBytes]), so the default
// holds between 6 and 18 MiB of form content.
//
// # Corpus evidence
//
//   - pdfjs issue19281.pdf: extracting the text of its 350 pages before and
//     after flattening spent 2.0 s of 9.9 s CPU parsing form XObjects, the
//     same forms again on each page; with the cache, all content parsing
//     takes 0.2 s.
func MaxFormCacheBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/formCacheShare, 1)
}

// textVisibilityCacheShare divides the stream budget into the text visibility
// cache bound: [MaxTextVisibilityCacheBytes] is MaxStreamBytes over it.
// That function says why the cache gets a sixty-fourth.
const textVisibilityCacheShare = 64

// MaxTextVisibilityCacheBytes returns the bound on the text visibility
// verdicts a document keeps cached, page by page, counted in the bytes the
// verdicts retain: a sixty-fourth of MaxStreamBytes and never below 1, so 4
// MiB under the default budget. It is an anti-DoS guard, not spec-mandated: a
// crafted file can set many pages of white text, each verdict costing a
// rendering, so the cache empties rather than grows without bound. A verdict
// larger than the bound is not cached and is worked out again at each read,
// which costs time, never a wrong answer.
//
// It moves with MaxStreamBytes, which bounds the content each page's glyphs
// come from: a verdict holds a few dozen bytes a glyph, far fewer than the
// content bytes that drew it, so a sixty-fourth holds the verdicts of about a
// hundred thousand glyphs, many documents' worth of white text.
func MaxTextVisibilityCacheBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/textVisibilityCacheShare, 1)
}

// objectShare divides the stream budget into the bound on what one object's
// parse holds: [MaxObjectBytes] is MaxStreamBytes over it. That function says
// why an object gets a quarter.
const objectShare = 4

// minObjectBytes is the least [MaxObjectBytes] returns, 16 MiB, eight times
// the largest object of real documents, so that a caller who lowers the stream
// budget to bound streams still reads them.
const minObjectBytes = 16 << 20

// MaxObjectBytes returns the bound on what the parse of one indirect object
// holds: a quarter of MaxStreamBytes and never below 16 MiB, so 64 MiB under
// the default budget. It is an anti-DoS guard, not spec-mandated: ISO
// 32000-1, 7.3.10 puts no bound on what an object holds between obj and
// endobj, nor 7.5.7 on an object an object stream stores.
//
// The parser charges each value as it builds it, by the sizes the Go runtime
// allocates for it ([ast.LeafBytes], [ast.ArrayBytes], [ast.DictBytes]), and
// stops at the value whose charge passes the bound, before it takes more. The
// syntax of one object costs between about 3 bytes of memory a byte, for an
// array of references or numbers, and 44, for dictionaries of one entry, so a
// bound on the syntax would either refuse dense objects that hold little or
// let tiny dictionaries hold several times more. Under the default budget a
// flat array may hold 2,097,151 references (24 MB of syntax), or 190,110
// dictionaries <</A 1>> (1.5 MB); one string is bounded by the lexer at 10
// MB. A stream's data is not charged: its loader reads it when asked. An
// object an object stream stores is charged the same way, so a small file
// that inflates to a large object meets the same bound.
//
// Past it the object reads as a damaged one: resolving it fails with
// ErrMalformedPDF. A page tree root past it leaves no page tree, and a call
// that needs the pages returns that error; a page, a field, an annotation, a
// font or an outline item past it is skipped as a damaged one is. A trailer
// and the dictionary of a cross-reference stream are bounded the same way.
//
// A quarter, as the page content bound is, so that the object cache holds
// four objects at the bound (see [MaxObjectCacheBytes]). It moves with
// MaxStreamBytes: a caller that raises the stream budget to read a heavy
// document reads its large objects too.
//
// # Corpus evidence
//
//   - All corpora: the object whose parse holds the most among the 1.48
//     million of the 5,530 files of pdfjs, pdfcpu, govdocs/pdf, verapdf,
//     litho/pdf, pdf20 and facturx is a Type0 font of pdfjs issue16553.pdf
//     whose descendant is written direct, 2,096,392 bytes, then the number
//     tree of 65,538 entries of bug1978317.pdf and a CIDFontType2 /W array of
//     issue15813.pdf, 2.09 MB each: the default leaves 32 times the largest,
//     the floor 8 times. The 99.9th percentile is 12 KB in pdfjs, 9 KB in
//     govdocs/pdf and 79 KB in verapdf.
//   - probe, txt: Gotenberg 9.10.3 writes the /ParentTree of a tagged
//     document as one /Nums with a direct array of references a page, about 8
//     bytes a reference: 2,000 pages of 300 marked-content items make an
//     object of 600,000 references, 6.9 MB of syntax holding about 19 MB,
//     which reads within the default; a bound of a sixty-fourth of the
//     stream budget on its syntax, 4 MiB, would refuse it.
//   - probe, pdf: a field of a million direct kids, a 33 MB file, held 406
//     MiB parsed and 622 MiB in all while its form was listed, and a page
//     tree root of a million direct kids, 41 MB, 779 MiB while its pages were
//     counted.
//   - probe, pdf: the running charge reads 0.91 of the live heap for an
//     array of references, 1.00 for dictionaries of one entry, 0.93 for
//     reals and 0.85 for strings of 45 bytes.
func MaxObjectBytes(l models.Limits) int64 {
	return max(WithDefaults(l).MaxStreamBytes/objectShare, minObjectBytes)
}

// objectCacheObjects is how many objects at the bound the object cache holds:
// [MaxObjectCacheBytes] is MaxObjectBytes times it.
const objectCacheObjects = 4

// MaxObjectCacheBytes returns the bound on what the parsed objects a document
// keeps cached hold: four times [MaxObjectBytes], so MaxStreamBytes itself,
// 256 MiB, under the default budget, and never below 64 MiB. It is an
// anti-DoS guard, not spec-mandated: the cache counts objects too
// (models.Limits.MaxCachedObjects), but an object can hold up to 64 MiB, and
// fifty thousand of them would hold terabytes. Past the bound, objects not
// read lately make room, as past the count, which costs parsing them again if
// they are asked for, never a wrong answer.
//
// What an object holds is what the parser charged for it, taken when it is
// cached, and a stream's data at the length the file gives it, which its
// loader keeps once read for as long as the stream is cached. The count stays
// within a tenth of the live heap of parsed dictionaries, arrays and numbers,
// and above it for strings and for the data of streams nothing reads.
//
// It moves with MaxStreamBytes, as the object bound does. Four times that
// bound, so that every object that parses fits in the cache, a stream's data
// aside, and none is parsed again at each use for being too large to keep.
//
// # Corpus evidence
//
//   - All corpora: extracting the text of every page of the 5,522 files that
//     open, the cache holds at most 55.7 MB, in pdfjs bug1978317.pdf, then
//     46.9 MB in pdf.pdf and 43.3 MB in issue19281.pdf, so the default leaves
//     4.6 times the largest. The median document holds 37 KB in pdfjs and
//     233 KB in govdocs/pdf.
//   - All corpora: on those three and on issue2098.pdf, the live heap the
//     cache holds is 0.94 to 1.07 times its count. It is less where the
//     count holds stream data nothing read: 0.80 times on issue20722.pdf,
//     and 0.01 on govdocs/pdf thread_000_000164.pdf, whose scanned images
//     text extraction never decodes.
func MaxObjectCacheBytes(l models.Limits) int64 {
	return MaxObjectBytes(l) * objectCacheObjects
}

// MaxViolationsPerRule caps the violations of one rule a validation run keeps,
// and the format violations of one class a document's record of them keeps.
// Anti-DoS guard, not spec-mandated: a rule fails once per element, operator,
// glyph or object that breaks it, so a document of a million headings out of
// order states a million violations, each with its own context, and holding
// them took more memory than the parsed document. Every rule that fails keeps
// its first violations, in the order the checks state them, and the run counts
// the others without building them, so the verdict and the set of failing
// rules stay what they are. veraPDF lists 100 failed checks of a rule by
// default (--maxfailuresdisplayed) and counts the rest the same way.
//
// The record of format violations the parse of each object finds keeps, for
// each class, the first ones of the document by object number and counts the
// rest on their objects: a class answers to one rule, so a report never shows
// more of it than this bound, and its count stays exact.
//
// # Corpus evidence
//
//   - All corpora: the most format violations of one class a document
//     records is 129 non-hexadecimal characters in hex strings (pdfjs
//     poppler-742-0-fuzzed.pdf, 128 of them in one object) and 110,776
//     object header findings (pdf.pdf, which no rule reads from the record);
//     every other class stays under 150, and no report moves.
const MaxViolationsPerRule = 100
