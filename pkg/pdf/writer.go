package pdf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/bookmarks"
	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/internal/remediation"
	"github.com/gotenberg/litho/pkg/internal/tagging"
	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/plugins"
)

// WriteOption configures the behavior of [Writer.WriteTo], [Split], [Merge],
// [Compose] and [Pipeline.WriteTo]. Given to [NewWriter], an option is a default for the
// Writer's WriteTo, which the same option given to WriteTo overrides.
// WriteOption closures must be safe to call from any goroutine.
type WriteOption func(*writeOpts)

type writeOpts struct {
	fullRewrite       bool
	version           string
	xrefStream        bool
	packObjectStreams bool
	dedupStreams      bool
	recompressImages  bool
	compressStreams   bool
	subsetFonts       bool
	// imageQuality is the JPEG quality of [WithImageQuality], 0 when not
	// given, and maxImageDPI the resolution of [WithMaxImageDPI], 0 when not
	// given or when it asks for no maximum.
	imageQuality int
	maxImageDPI  float64
	logger       *slog.Logger
	bookmarks    *BookmarkOptions
	tempDir      string
	encrypt      *models.EncryptConfig
	// inTheClear writes the output unencrypted, whatever [Writer.Encrypt] or
	// [WithEncryption] asks for (see [inTheClear]).
	inTheClear bool
	// encryptionRemoval writes the output in the clear rather than under its
	// source's encryption (see [WithEncryptionRemoval]).
	encryptionRemoval bool
	// droppedSignatures receives the signatures the output drops (see
	// [WithDroppedSignatures]).
	droppedSignatures *[]models.DroppedSignature
	// signatureRemoval allows the output to drop the signatures of its inputs
	// (see [WithSignatureRemoval]).
	signatureRemoval bool
	// droppedDeferred marks a scratch write (see [withDroppedDeferred]).
	droppedDeferred bool
	// compactionSkipped receives whether the output left out the compaction
	// asked for (see [WithCompactionSkipped]).
	compactionSkipped *bool
	// compactionReport receives what the compaction passes left as they
	// were (see [WithCompactionReport]).
	compactionReport *models.CompactionReport
	// compactionLog, when not nil, is the record the compaction passes of
	// this write fill, handed to compactionReport once the write succeeds
	// (see [writeOpts.recordCompaction]).
	compactionLog *models.CompactionReport
	// pageSize is the media box [WithDefaultPageSize] names, nil for US
	// Letter, and pageSizeErr the refusal of the size it was given.
	pageSize    ast.PdfArray
	pageSizeErr error
	// concurrency is the number [WithPipelineConcurrency] names, 0 for the
	// default, and concurrencyErr the refusal of the number it was given.
	concurrency    int
	concurrencyErr error
}

// Page sizes a default page size may take. ISO 32000-1, Annex C.2, Table C.1
// bounds a page between 3 by 3 and 14,400 by 14,400 units, and ISO 19005-2,
// 6.1.13 and ISO 19005-4, 6.1.9 require it of every page boundary.
const (
	minPageSize = 3.0
	maxPageSize = 14400.0
)

// checkPageSize reports a page width by height points whose sides do not
// both lie in [minPageSize, maxPageSize], NaN included, as an error wrapping
// [ErrInvalidPageSize]: the default page size of a write, the page of a
// composition and the paper of a conversion.
func checkPageSize(width, height float64) error {
	if pageSideAllowed(width) && pageSideAllowed(height) {
		return nil
	}
	return fmt.Errorf("%w: %g by %g, each side must lie between %g and %g", ErrInvalidPageSize, width, height, minPageSize, maxPageSize)
}

// pageSideAllowed reports whether v lies in [minPageSize, maxPageSize]; NaN
// does not.
func pageSideAllowed(v float64) bool {
	return v >= minPageSize && v <= maxPageSize
}

// WithDefaultPageSize sets the size, in points, a write tries for a page with
// no usable media box, after the sizes of the document's own pages. Without it,
// the write tries none.
//
// ISO 32000-1, 7.7.3.3, Table 30 makes /MediaBox required and gives it no
// default. A viewer draws a page without one on US Letter, which is what
// [Reader.Page] reports. The option applies to a page that neither states nor
// inherits a media box a viewer uses.
//
// Every rewrite, split, merge, insertion and remediation gives such a page a
// media box. The write tries the widths and heights the document's pages have,
// the one most pages have first and a tie going to the size the earliest page
// has. It tries each in its own orientation, then turned a quarter. It tries
// this size last.
//
// The page gets the first size that holds everything it paints: its text,
// paths, images, forms and annotations, within the region a viewer showed of
// it. When none holds it, or what it paints cannot be measured, the page gets
// US Letter, what a viewer showed. No write shows less of a page than a viewer
// did. Every media box it gets starts at 0 0.
//
// The output may show the page at a size a viewer did not show for the source.
// The rest of the document is the best evidence of the size the producer meant.
// A crop box the page states is kept, and a viewer clips it against the new
// media box.
//
// [Split] takes the sizes from every page of its source, and [Merge] from every
// page of its sources. A [Writer] takes them from the pages of its document and
// of the documents [Writer.InsertPages] takes pages from.
//
// width and height must lie between 3 and 14,400, the page sizes ISO 32000-1,
// Annex C.2, Table C.1 allows. Otherwise the write fails with
// [ErrInvalidPageSize]. Given to [NewWriter], the option also sizes the pages a
// remediation of the Writer repairs.
func WithDefaultPageSize(width, height float64) WriteOption {
	return func(o *writeOpts) {
		if err := checkPageSize(width, height); err != nil {
			o.pageSize, o.pageSizeErr = nil, err
			return
		}
		o.pageSize = ast.PdfArray{ast.PdfInt(0), ast.PdfInt(0), pageExtent(width), pageExtent(height)}
		o.pageSizeErr = nil
	}
}

// pageExtent returns v, a page extent within the sizes a page may take, as a
// media box writes it: an integer when it is a whole number, a real otherwise.
func pageExtent(v float64) ast.PdfObject {
	if v == math.Trunc(v) {
		return ast.PdfInt(int64(v))
	}
	return ast.PdfReal(v)
}

// WithFullRewrite forces a clean rewrite of the entire file instead of an
// incremental update. Required for operations that touch every object
// (encrypt, decrypt, flatten). A Writer that signs ([Writer.Sign]) writes the
// rewrite, then signs it in an incremental update on top. The rewrite leaves
// out the source's signatures (see [Writer.DroppedSignatures]).
func WithFullRewrite() WriteOption {
	return func(o *writeOpts) {
		o.fullRewrite = true
	}
}

// WithEncryption encrypts the output with cfg. It applies to
// [Writer.WriteTo], [Split], [Merge], [Compose] and [Pipeline.WriteTo], and to
// [NewWriter], where it asks for the encryption as [Writer.Encrypt] does.
//
// Without it, an output written from one encrypted source keeps that
// source's encryption: the same /Encrypt dictionary, so the same passwords,
// permissions and methods, and the same file key (see [Writer.WriteTo]). An
// output written from several sources cannot keep several keys, so [Merge]
// and [Compose] of an encrypted source need this option or
// [WithEncryptionRemoval], and return [ErrEncryptionDropped] otherwise.
//
// Encryption describes the OUTPUT, not the input. [Merge] may therefore take
// sources opened under different passwords and write them all under the
// single key derived from cfg.
//
// On [Writer.WriteTo] this is equivalent to [Writer.Encrypt] and likewise
// forces a full rewrite, since every string and stream must be encrypted. It
// replaces the encryption Encrypt or NewWriter asked for, and it overrides
// [WithEncryptionRemoval].
func WithEncryption(cfg models.EncryptConfig) WriteOption {
	return func(o *writeOpts) {
		o.encrypt = &cfg
	}
}

// WithEncryptionRemoval writes the output in the clear rather than under the
// encryption of its source. It is the option form of
// [Writer.RemoveEncryption], and applies to [Writer.WriteTo], [Split],
// [Merge], [Compose] and [Pipeline.WriteTo]. [WithEncryption] or
// [Writer.Encrypt], given with it, overrides it. On an unencrypted source it
// changes nothing.
//
// Without it, [Writer.WriteTo] and [Split] keep an encrypted source's
// encryption, and [Merge] and [Compose] of an encrypted source return
// [ErrEncryptionDropped], as [Writer.WriteTo] does after [Writer.InsertPages]
// or [Writer.StampPDF] took content from one. Given to [Pipeline.WriteTo], it applies to every
// stage of the pipeline and of the pipelines a [Pipeline.MergePipelines]
// stage merges; given to [Pipeline.Split], [Pipeline.Merge] or
// [Pipeline.Compose], that stage only; given to [Pipeline.MergePipelines],
// that stage and every stage of the pipelines it merges, as
// [WithSignatureRemoval] does.
func WithEncryptionRemoval() WriteOption {
	return func(o *writeOpts) {
		o.encryptionRemoval = true
	}
}

// inTheClear writes the output unencrypted, whatever encryption
// [Writer.Encrypt] or [WithEncryption] asks for, and whatever its source's
// encryption is. Unlike [WithEncryptionRemoval], it does not allow [Merge] or
// [Compose] of an encrypted source. A [Pipeline] writes each
// intermediate file it reopens with it: it has no password to reopen an
// encrypted one with, and it encrypts its own output instead (see
// [executor.carryEncryption]). The guards of [Writer.WriteTo] still read the
// encryption the Writer was asked for, so a signature asked for beside it is
// refused as it is on the output.
func inTheClear() WriteOption {
	return func(o *writeOpts) {
		o.inTheClear = true
	}
}

// outputEncryption returns how a write with these options encrypts an output
// written from a source whose security handler is keep, nil when the source
// is not encrypted: under the encryption [WithEncryption] asks for, under
// keep, or in the clear.
func (o writeOpts) outputEncryption(keep *crypto.Handler) *mutations.Encryption {
	switch {
	case o.inTheClear:
		return nil
	case o.encrypt != nil:
		internal := *o.encrypt
		return &mutations.Encryption{Config: &internal}
	case o.encryptionRemoval || keep == nil:
		return nil
	}
	return &mutations.Encryption{Keep: keep}
}

// refuseDroppingEncryption returns [ErrEncryptionDropped] for an output
// written from several sources, which cannot keep the encryption of the one
// of sources that is encrypted, or that a [Pipeline] wrote from an encrypted
// document, unless o gives [WithEncryption] or [WithEncryptionRemoval]. what
// names the operation.
func (o writeOpts) refuseDroppingEncryption(what string, sources []*Reader) error {
	if o.encrypt != nil || o.encryptionRemoval {
		return nil
	}
	for i, src := range sources {
		if src != nil && src.derivesFromEncrypted() {
			return fmt.Errorf("%w: %s source %d is encrypted; pass WithEncryptionRemoval or WithEncryption", ErrEncryptionDropped, what, i)
		}
	}
	return nil
}

// takesFrom records that the Writer method named method takes content from
// src, for [Writer.refuseDroppingForeignEncryption].
func (w *Writer) takesFrom(method string, src *Reader) {
	if src.derivesFromEncrypted() {
		w.foreignEncrypted = append(w.foreignEncrypted, method)
	}
}

// refuseDroppingForeignEncryption returns [ErrEncryptionDropped] when a
// queued call took content from another encrypted Reader and the output
// would carry it without that Reader's encryption, as a [Merge] would: the
// output can keep one encryption only, the Writer's source's at most. Only a
// new encryption ([Writer.Encrypt], [WithEncryption], encrypt here) or a
// removal ([Writer.RemoveEncryption], [WithEncryptionRemoval]) says what the
// output carries instead.
func (w *Writer) refuseDroppingForeignEncryption(cfg writeOpts, encrypt *models.EncryptConfig) error {
	if len(w.foreignEncrypted) == 0 || w.encryptCfg != nil || encrypt != nil || w.decrypt || cfg.encryptionRemoval {
		return nil
	}
	return fmt.Errorf("%w: Writer.%s takes content from an encrypted Reader; pass WithEncryptionRemoval or WithEncryption", ErrEncryptionDropped, w.foreignEncrypted[0])
}

// keptEncryptionError translates a refusal to keep a source's encryption,
// which the security handler reports wrapping
// [crypto.ErrUnsupportedEncryption], into [ErrUnsupportedEncryption] with the
// way out.
func keptEncryptionError(err error) error {
	if err != nil && errors.Is(err, crypto.ErrUnsupportedEncryption) {
		return fmt.Errorf("%w: %v; pass WithEncryptionRemoval or WithEncryption", ErrUnsupportedEncryption, err)
	}
	return err
}

// compactOptions maps the public write options onto the mutations layer's
// compaction selector, keeping that internal type out of every public
// signature the same way [writeOpts.internalEncrypt] does.
func (o writeOpts) compactOptions() mutations.CompactOptions {
	return mutations.CompactOptions{
		PackObjectStreams: o.packObjectStreams,
		DedupStreams:      o.dedupStreams,
		RecompressImages:  o.recompressImages,
		CompressStreams:   o.compressStreams,
		SubsetFonts:       o.subsetFonts,
		ImageQuality:      o.imageQuality,
		MaxImageDPI:       o.maxImageDPI,
		Log:               o.compactionLog,
	}
}

// compacts reports whether the write asks for a compaction pass: one of the
// options that run on a full rewrite alone.
func (o writeOpts) compacts() bool {
	return o.packObjectStreams || o.dedupStreams || o.recompressImages || o.compressStreams ||
		o.subsetFonts || o.imageQuality > 0 || o.maxImageDPI > 0
}

// internalEncrypt translates the requested encryption into the internal
// config the write engine consumes, or nil when none was requested.
//
// Converting here is what lets [Split] and [Merge] hand the value straight to
// the mutations layer while [models.EncryptConfig] stays out of every public
// signature.
func (o writeOpts) internalEncrypt() *models.EncryptConfig {
	if o.encrypt == nil || o.inTheClear {
		return nil
	}
	internal := *o.encrypt
	return &internal
}

// WithVersion sets the PDF version in the output header (e.g., "2.0").
//
// It applies to full rewrites only. An incremental update keeps the header of
// the bytes it appends to.
//
// As with [WithObjectStreams], the document a Writer edits after a remediation
// that kept a later round, or after a [Pipeline] Split or Merge, is a file
// litho wrote for it. [Writer.WriteTo] rewrites that file in full when this
// option is given, unless the file still carries a signature a rewrite would
// drop.
func WithVersion(version string) WriteOption {
	return func(o *writeOpts) {
		o.version = version
	}
}

// WithXRefStream forces cross-reference stream format (PDF 1.5+) instead
// of a traditional xref table. The output declares at least PDF 1.5
// accordingly, since a reader honoring an earlier declaration cannot parse a
// cross-reference stream at all.
//
// ISO 19005-1, 6.1.4 forbids cross-reference streams, so after
// [Writer.RemediatePDFA] at PDF/A-1a or PDF/A-1b, [Writer.WriteTo] refuses
// this option with [ErrPDFA1ForbidsObjectStreams] and writes nothing.
func WithXRefStream() WriteOption {
	return func(o *writeOpts) {
		o.xrefStream = true
	}
}

// WithObjectStreams packs eligible objects into compressed object streams
// (ISO 32000-1, 7.5.7), which removes the per-object "N 0 obj"/"endobj"
// overhead and compresses the dictionaries themselves.
//
// A full rewrite packs without it when a document it takes objects from does,
// one source of a [Merge] or a [Compose] being enough, and writes the others
// object by object. It writes every one object by object where the output
// cannot hold object streams: it declares a version before PDF 1.5, that of
// its sources or the one [WithVersion] asks for, it claims PDF/A-1 in its XMP
// metadata or comes out of a remediation to it, or it keeps an encryption that
// writes streams in the clear beside enciphered strings. The option asks for
// packing whatever the sources are.
//
// It applies to the full-rewrite path only. An incremental update appends to
// the original bytes and leaves their packing untouched, so the option has no
// effect there. The document a Writer edits after a remediation that kept a
// later round, or after a [Pipeline] Split or Merge, is a file litho wrote for
// it, not the caller's. [Writer.WriteTo] rewrites that file in full when this
// option, [WithDedup], [WithImageRecompression], [WithStreamCompression],
// [WithFontSubsetting], [WithImageQuality] or [WithMaxImageDPI] is given,
// signed or not, unless the file still carries a signature a rewrite would
// drop.
//
// Packing implies a cross-reference stream, since a traditional table cannot
// name a compressed object, and litho writes one whether or not
// [WithXRefStream] was passed.
//
// Object streams and cross-reference streams are both PDF 1.5 constructs. A
// packed output declares at least PDF 1.5 even when the source declared less,
// in the header and in the catalog /Version entry when the source carried one.
//
// A document that must keep an earlier version must not be packed. ISO 19005-1
// is written against PDF 1.4 and its 6.1.4 forbids cross-reference streams
// outright, so packing a PDF/A-1 file costs it conformance. After
// [Writer.RemediatePDFA] at PDF/A-1a or PDF/A-1b, [Writer.WriteTo] refuses this
// option with [ErrPDFA1ForbidsObjectStreams] and writes nothing. [WithDedup]
// needs no cross-reference stream and is the compaction such an output takes.
//
// An encrypted output is packed too. The pass runs before the objects are
// encrypted, and the encryption then covers each object stream as one stream,
// which is how ISO 32000-1, 7.5.7 has the strings it holds encrypted, never
// separately.
func WithObjectStreams() WriteOption {
	return func(o *writeOpts) {
		o.packObjectStreams = true
	}
}

// WithDedup merges byte-identical stream objects in the output, pointing every
// reference at one survivor. A document that embeds the same image, font
// program or ICC profile more than once carries one copy instead.
//
// Only streams are merged. Two identical dictionaries are left alone, because
// structure elements, form fields and annotations are resolved by object
// number, and collapsing a pair of those changes what the document means
// rather than how it is stored.
//
// Like [WithObjectStreams] this applies to the full-rewrite path only, and to
// an encrypted output too: the pass compares the streams before encryption
// derives a per-object key from the object number (ISO 32000-1, 7.6.2), so
// the survivor is encrypted once, under its own number.
func WithDedup() WriteOption {
	return func(o *writeOpts) {
		o.dedupStreams = true
	}
}

// WithImageRecompression re-encodes image XObjects losslessly in the output,
// keeping each re-encoding only when it is smaller. Every image's samples
// decode exactly as before, and each re-encoding is decoded again and
// compared with the original samples before it is written.
//
// An image stored without compression or under FlateDecode, LZWDecode,
// RunLengthDecode, ASCIIHexDecode or ASCII85Decode is re-encoded with
// FlateDecode at its best compression and a PNG predictor where that helps
// (ISO 32000-1, 7.4.4.4). Only /Filter, /DecodeParms and the data change.
//
// Such an image that is 8-bit DeviceRGB or ICCBased RGB and uses at most 256
// colours may instead become an Indexed image over its own colour space (ISO
// 32000-1, 8.6.6.3), with 1, 2, 4 or 8 bits per pixel, when that is smaller.
// Every pixel keeps its colour, and a colour-key /Mask is renumbered to the
// indices of the colours it masked.
//
// A JPEG image (DCTDecode alone) keeps its filter and its dictionary. Its data
// is re-coded with Huffman tables fitted to its own statistics (ITU-T T.81,
// Annex K.2) and without restart intervals, which codes the same quantized
// coefficients in fewer bytes.
//
// Only sequential JPEG qualifies. Progressive JPEG, JPEG 2000, JBIG2 and CCITT
// images are left alone, and nothing is downsampled or recompressed lossily. An
// image is also left alone when its data decodes only by salvage, or a filter
// plugin ([WithFilterPlugin]) claims one of its filters.
//
// An image past [models.Limits.MaxImagePixels] of [WithLimits] is read a row
// at a time, once for each encoding weighed, and never held decoded where
// its filter is one FlateDecode, LZWDecode or BrotliDecode without a
// predictor; another chain is decoded whole within
// [models.Limits.MaxStreamBytes]. It gets the re-encoding it gets under a
// larger budget. A JPEG past it is left alone.
//
// Like [WithObjectStreams] this applies to the full-rewrite path only, and to
// an encrypted output too: the pass re-encodes each image before encryption
// replaces its data with ciphertext. The output stays deterministic: the same
// input and options give the same bytes.
//
// It costs time where the other compaction options cost almost none.
// Compressing at zlib's best level takes seconds on an image-heavy file that
// [WithObjectStreams] and [WithDedup] rewrite in milliseconds.
func WithImageRecompression() WriteOption {
	return func(o *writeOpts) {
		o.recompressImages = true
	}
}

// WithImageQuality re-encodes the continuous-tone images of the output as
// JPEG at quality q, keeping each re-encoding only when it is smaller. It
// trades fidelity for size on purpose: the samples a reader decodes are no
// longer those of the source.
//
// q runs from 1 to 100 and scales the quantization tables of ITU-T T.81,
// Annex K as libjpeg and most encoders do: 100 keeps the most detail and
// the most bytes, 1 the fewest of both. A value below 1 is read as 1 and one
// above 100 as 100. Without this option no image is encoded lossily.
//
// An image qualifies when it has 8 bits a component in DeviceGray,
// DeviceRGB, DeviceCMYK, CalGray, CalRGB or an ICCBased space of one, three
// or four components (ISO 32000-1, 8.9.5.1 and 7.4.8). It becomes a baseline
// JPEG, its chroma at half resolution below quality 90. Its /Decode,
// /Intent, /Interpolate, colour space and ICC profile, soft mask, alternate
// text and structure stay as they were. When the JPEG is not smaller by an
// eighth than the same samples encoded losslessly with FlateDecode, that
// encoding is kept instead.
//
// These images are left as they are:
//
//   - stencil masks and images of 1, 2, 4 or 16 bits a component;
//   - Indexed, Lab, Separation and DeviceN images, and images with a
//     colour-key /Mask, which a changed colour would miss;
//   - images of few colours, a scanned page of black on white, a drawing or
//     a logo stored at 8 bits a component: at most 16 levels of grey, or 256
//     colours in RGB, unless they are JPEGs already;
//   - soft masks, which stay lossless;
//   - JPEG 2000, JBIG2 and CCITT images, and images whose filter a plugin
//     claims ([WithFilterPlugin]);
//   - images past the image budget of [WithLimits], and images whose data
//     does not decode whole.
//
// An image that is a JPEG already is re-encoded only when the quality its
// quantization tables were made at is above q, and only when the result is
// smaller: each generation of JPEG coding loses detail of its own, so a JPEG
// at or below q keeps its bytes. With [WithMaxImageDPI], a JPEG it
// downsamples is encoded at the lower of its own quality and q.
//
// What it costs a picture: at 75 a photograph looks as it did at a normal
// viewing distance, with faint blocks in smooth skies and gradients when
// enlarged; a screenshot or a scanned page of text gains a haze of ringing
// around its strokes and loses crispness in coloured text, though its
// lossless encoding is often as small and is then kept. At 50 the blocks and
// the ringing show at 100 per cent zoom. An image drawn larger than its
// pixels, a small picture enlarged across a page, shows its blocks enlarged
// with it, and sharp coloured edges, in a diagram or a picture of few
// colours, take the most of it. Text, line art and shadings drawn as vectors
// are never touched.
//
// It costs time: every qualifying image is decoded and encoded again, which
// takes seconds on a file of many large photographs.
//
// Like [WithObjectStreams] it applies to the full-rewrite path only, and to
// an encrypted output too: the pass runs before encryption. With
// [WithImageRecompression], this pass runs first, and the lossless pass then
// compresses again what this one wrote losslessly. The output stays
// deterministic: the same input and options give the same bytes on every
// machine.
func WithImageQuality(q int) WriteOption {
	return func(o *writeOpts) {
		o.imageQuality = min(max(q, 1), 100)
	}
}

// WithMaxImageDPI downsamples each image of the output that a page draws at
// more than one and a half times dpi pixels an inch, to dpi pixels an inch.
// It trades fidelity for size on purpose: the image keeps its place and size
// on the page and loses the detail finer than dpi.
//
// An image's resolution is how many of its pixels fall in an inch where a
// page draws it (ISO 32000-1, 8.9.5 and 8.3.4). litho finds every place an
// image is drawn, through pages, form XObjects, tiling patterns, Type 3
// glyphs, soft-mask groups and annotation appearances, and takes the largest
// size it is drawn at, so that no place it is drawn shows it under dpi. Each
// side of the image is measured along its own direction, so a rotated or
// skewed placement counts at its true size, and a page's /UserUnit counts.
// The coarser side gives the image's resolution, and both sides are scaled
// by one factor: the image keeps its shape and no side falls under dpi.
//
// An image drawn at between dpi and one and a half times dpi keeps its
// pixels, the threshold Ghostscript and Acrobat Distiller apply by default:
// averaging an image down by less than a third blurs every edge for a small
// saving. A reduced image takes the pixels its coarser side needs at dpi,
// rounded up. Each new pixel is the mean of the source area it covers,
// computed in integers in the image's own colour space. A soft mask is
// reduced by the same rule over the places its image is drawn, so an image
// and a mask of one size stay of one size, and it stays lossless.
//
// A reduced image is written as JPEG at the quality [WithImageQuality] gives
// when it qualifies there, and a JPEG at the lower of its own quality and
// that one, or its own quality without the option; otherwise, and unless the
// JPEG is smaller by an eighth, it is written with FlateDecode. A reduced image is kept
// only when it is smaller than what it replaces.
//
// The images [WithImageQuality] leaves alone keep their pixels too, but for
// Lab, Separation and DeviceN images, which are reduced and written
// losslessly. So does an image drawn nowhere litho can see, or whose drawn
// size it cannot vouch for: one drawn by a content stream that does not
// read, deeper than the form depth budget of [WithLimits] or more than 65,536
// times, or named from outside the resources of the content litho reads. So
// do an image with /Measure or /PtData, whose coordinates may count its
// pixels, and an image whose soft mask has a /Matte, which ISO 32000-1,
// 11.6.5.3 needs the same size as the image.
//
// An image past the MaxImagePixels of the reader's [WithLimits] is read a
// row at a time, never held whole, when it is downsampled to within it, and
// is written as it would be under a larger budget. One that is not, or
// whose decoded samples pass MaxStreamBytes, keeps its pixels.
//
// dpi must be positive and finite. Zero, a negative value, NaN and infinity
// ask for no maximum, and the option then changes nothing. Without the
// option no image is downsampled.
//
// What it costs a picture: at 150 dpi a photograph looks as it did on a
// screen and in an office print, and loses the fine detail a 300 dpi print
// shows; a scanned page or a screenshot keeps text of 9 points and more
// readable, with softer strokes. At 96 dpi a photograph still looks right
// on a screen at 100 per cent, and small text in a picture blurs. A plan or
// a chart stored as an image loses its finest lines and hatching, which
// average to grey. Text, line art and shadings drawn as vectors are never
// touched.
//
// It costs time: litho reads every content stream of the document to find
// where its images are drawn, then decodes and encodes each image it
// reduces.
//
// Like [WithObjectStreams] it applies to the full-rewrite path only, and to
// an encrypted output too. With [WithImageRecompression], this pass runs
// first. The output stays deterministic: the same input and options give
// the same bytes on every machine.
func WithMaxImageDPI(dpi float64) WriteOption {
	return func(o *writeOpts) {
		o.maxImageDPI = 0
		if dpi > 0 && !math.IsInf(dpi, 1) {
			o.maxImageDPI = dpi
		}
	}
}

// WithStreamCompression compresses with FlateDecode (ISO 32000-1, 7.4.4) the
// streams of the output that carry no filter, losslessly: content streams,
// font programs, ICC profiles, embedded files and the like that a producer
// wrote plain. A compression is kept only when the stream comes out smaller.
// Every reader decodes the bytes the stream held, so pages draw and extract as
// before. Only /Filter and /Length change.
//
// XMP metadata streams stay plain: ISO 19005-1, 6.7.2 forbids a filter on the
// document's, and XMP is meant to be readable without one. Images are left to
// [WithImageRecompression]. A stream whose data passes the stream budget of
// [WithLimits] is left as it is.
//
// It applies to the full-rewrite path only, as [WithObjectStreams] does, and
// to an encrypted output too: the pass runs before encryption. The output
// stays deterministic.
//
// It costs time in proportion to the plain bytes it compresses, at zlib's
// default level, far less than [WithImageRecompression].
func WithStreamCompression() WriteOption {
	return func(o *writeOpts) {
		o.compressStreams = true
	}
}

// WithFontSubsetting subsets the embedded font programs to the glyphs the
// document can show, losslessly. It covers TrueType (/FontFile2), CFF
// (/FontFile3 /Type1C and /CIDFontType0C) and Type 1 (/FontFile) programs.
//
// A program keeps every glyph that a content stream, a form, a pattern, a
// Type 3 glyph procedure or an annotation appearance can select through each
// font drawing from the program. It also keeps .notdef and the glyphs those
// draw. The other glyphs keep their glyph IDs, or their Type 1 glyph names, and
// lose their outlines. No reference into the program changes: /Widths, /W,
// /ToUnicode, /CIDToGIDMap, /CIDSet and /CharSet stay right, every page renders
// and extracts as before, and the compliance verdicts do not move. The font's
// name gains no subset tag.
//
// A program is left whole when litho cannot prove it saw every use of it:
//
//   - Something other than the fonts and resources ISO 32000-1 defines holds
//     it.
//   - A stream drawing with it does not decode.
//   - A default appearance string names its font (a reader filling a field
//     types with it).
//   - A widget appearance drawing with it may be regenerated
//     (/NeedAppearances).
//
// OpenType programs are left whole too. So are Type 1 programs litho cannot
// rewrite exactly (an ASCII-hex encrypted portion, a seac in a subroutine).
// Nothing is subset in a document holding a signature or an XFA form, nor in
// one whose content streams are read with their resource dictionaries more
// times than the larger of 65,536 and four per object it writes, or than
// 4,194,304: forms shared by that many dictionaries mark a crafted document.
// A subset is kept only when it is smaller.
//
// It applies to the full-rewrite path only, as [WithObjectStreams] does, and
// to an encrypted output too, as every compaction option does: all run before
// encryption. The output stays deterministic.
//
// A subset font holds only the glyphs the document shows. Text added to the
// document later in that font, by an editor or a form, finds no glyph to draw.
// Ask for it only for a document that is final.
func WithFontSubsetting() WriteOption {
	return func(o *writeOpts) {
		o.subsetFonts = true
	}
}

// WithCompactionSkipped stores in *dst, once the output is written, whether
// the write skipped compaction.
//
// The write skipped compaction when it was given [WithObjectStreams],
// [WithDedup], [WithImageRecompression], [WithStreamCompression],
// [WithFontSubsetting], [WithImageQuality] or [WithMaxImageDPI] and applied
// none of them, because its output is an incremental update of the document
// the Writer edits. An update appends to that document's bytes and leaves them
// as they are (ISO 32000-1, 7.5.6). The seven options run on a full rewrite
// only, so the output is the one the write produces without them.
//
// It applies to [Writer.WriteTo], [Pipeline.WriteTo], [Split] and [Merge], the
// last two always rewriting. A write that fails leaves *dst as it was.
//
// An output encrypted anew ([WithEncryption]) is a full rewrite, compacted
// like any other. An edit of an encrypted source that keeps its encryption is
// an incremental update unless something else forces a rewrite.
func WithCompactionSkipped(dst *bool) WriteOption {
	return func(o *writeOpts) {
		o.compactionSkipped = dst
	}
}

// WithCompactionReport stores in *dst, once the output is written, what the
// compaction passes left as they were, by reason: the images
// [WithImageQuality] and [WithMaxImageDPI] did not re-encode, those
// [WithImageRecompression] could not read within a budget or for damage, and
// the font programs [WithFontSubsetting] left whole, or why it subset none.
// An object a pass leaves because re-encoding it saves nothing is not
// reported.
//
// It applies to [Writer.WriteTo], [Pipeline.WriteTo], [Split], [Merge] and
// [Compose]. A write that compacts nothing, an incremental update among them
// (see [WithCompactionSkipped]), stores an empty report. A write that fails
// leaves *dst as it was. A nil dst asks for nothing. Default: no report.
func WithCompactionReport(dst *models.CompactionReport) WriteOption {
	return func(o *writeOpts) {
		o.compactionReport = dst
	}
}

// withCompactionLog makes the compaction passes of the write fill log.
func withCompactionLog(log *models.CompactionReport) WriteOption {
	return func(o *writeOpts) {
		o.compactionLog = log
	}
}

// recordCompaction points o's compaction log at a record of its own when
// [WithCompactionReport] asks for one, and returns the function that hands
// the record to the caller once the write succeeded.
func (o *writeOpts) recordCompaction() func() {
	if o.compactionReport == nil {
		return func() {}
	}
	log := &models.CompactionReport{}
	o.compactionLog = log
	dst := o.compactionReport
	return func() { *dst = *log }
}

// WithWriteLogger injects a structured logger for write-phase diagnostics.
// Given to [NewWriter], it logs the Writer's [Writer.WriteTo], unless WriteTo
// is given a logger of its own. A nil logger leaves the document's own
// logger in place.
func WithWriteLogger(logger *slog.Logger) WriteOption {
	return func(o *writeOpts) {
		o.logger = logger
	}
}

// WithPipelineTempDir directs a [Pipeline] to place intermediate temp files
// in dir instead of [os.TempDir], the ones a remediation in a
// [Pipeline.Apply] stage writes included. Useful in sandboxed environments
// where the default temp directory is not writable. It sets what
// [WithTempDir] sets.
// An empty dir selects [os.TempDir].
func WithPipelineTempDir(dir string) WriteOption {
	return func(o *writeOpts) {
		o.tempDir = dir
	}
}

// The bounds of [WithPipelineConcurrency].
//
// # Corpus evidence
//
//   - probe, html: eight conversions of a 1 MB document of 344 pages,
//     merged on ten cores, take 25.9 s and peak at 716 MiB resident one
//     at a time, 17.9 s and 1.0 GiB two at a time, 11.6 s and 2.0 GiB
//     four at a time, 12.8 s and 3.8 GiB eight at a time.
//   - litho/stress: four conversions of docx-2000pages and four of
//     pptx-500slides, merged, take 5.4 s and 430 MiB one at a time, 3.2 s
//     and 478 MiB two at a time, 2.4 s and 831 MiB four at a time, 2.3 s
//     and 1.5 GiB eight at a time.
const (
	// defaultPipelineConcurrency caps the pipelines a
	// [Pipeline.MergePipelines] stage runs at once when the caller names no
	// number. Memory guard, not spec-mandated: each pipeline may spend its own
	// limits, a conversion up to twice [models.Limits.MaxConvertMemoryBytes],
	// so a host of many cores must not start as many as it has. Past four at
	// once the measured time no longer falls and the memory keeps growing.
	defaultPipelineConcurrency = 4
	// maxPipelineConcurrency is the most a caller may ask for. Anti-DoS
	// guard, not spec-mandated: past it the intermediate files and the
	// memory of the pipelines running at once outgrow any gain.
	maxPipelineConcurrency = 64
)

// WithPipelineConcurrency sets how many of the pipelines of a
// [Pipeline.MergePipelines] stage run at once: n in [1, 64], 1 running them
// in turn. Without it the number is the CPUs the process may use, at most
// 4. Any other n makes [Pipeline.WriteTo] fail with
// [ErrInvalidPipelineConcurrency] before a stage runs.
//
// More pipelines at once finish sooner and hold more: each spends memory
// within its own limits, and keeps its output in an intermediate file
// until the merge. The merged document is the same whatever the number.
func WithPipelineConcurrency(n int) WriteOption {
	return func(o *writeOpts) {
		if n < 1 || n > maxPipelineConcurrency {
			o.concurrencyErr = fmt.Errorf("%w: %d is not in [1, %d]", ErrInvalidPipelineConcurrency, n, maxPipelineConcurrency)
			return
		}
		o.concurrency, o.concurrencyErr = n, nil
	}
}

// WithTempDir directs the temp files litho writes to dir instead of
// [os.TempDir]. Passed to [NewWriter], it places the file a remediation writes
// to revalidate its output, and the temp files of the Writer's
// [Writer.WriteTo]. Passed to WriteTo, it places the temp files that write
// makes, the rewrite a signature goes on and the pages an insertion reads back
// to generate bookmarks, instead of the directory NewWriter was given. Passed
// to [Pipeline.WriteTo], it also places the pipeline's intermediate files, as
// [WithPipelineTempDir] does. Useful in sandboxed environments where the
// default temp directory is not writable: a remediation that cannot write
// there fails with [ErrRemediationUnverified], and a write with the error it
// met.
//
// [Split] and [Merge] write no temp file and ignore it.
func WithTempDir(dir string) WriteOption {
	return func(o *writeOpts) {
		o.tempDir = dir
	}
}

// WithBookmarks configures how [Split] and [Merge] handle the document
// outline.
//
// When omitted, the operation uses sensible defaults. [Split] uses
// [models.BookmarkUpdate] with [models.OrphanDrop] and
// PromoteOrphanChildren=true. [Merge] uses [models.BookmarkUpdate] with no
// wrapping.
func WithBookmarks(opts BookmarkOptions) WriteOption {
	return func(o *writeOpts) {
		copy := opts
		o.bookmarks = &copy
	}
}

// RemediateOption configures the behavior of [Writer.RemediatePDFA],
// [Writer.RemediatePDFUA], [Writer.RemediateWTPDF],
// [Writer.RemediateFacturX] and [Writer.RepairFacturX].
// RemediateOption closures must be safe to call from any goroutine.
type RemediateOption func(*remediateOpts)

type remediateOpts struct {
	lang            string
	preserveContent bool
	figureAlt       string
	tolerance       models.RegressionTolerance
	documentID      []byte
	fonts           plugins.FontProvider
	systemFonts     *fontFiles
	wholeFonts      bool
	// pdfua is the PDF/UA profile a PDF/A-based remediation targets too, ""
	// for none (see [WithPDFUA]).
	pdfua models.PDFUAProfile
}

// WithLanguage states the natural language of a document whose catalog
// /Lang is missing or not a well-formed BCP 47 tag, such as "en-US": the
// remediation writes it there. A document that states its language keeps
// it. Without this option no language is written, since litho cannot tell
// what a document that states none is written in: a PDF/UA remediation of
// such a document lists ISO 14289-1, 7.2 (ISO 14289-2, 8.4.4 for PDF/UA-2)
// in [models.RemediationReport.Residual] and its output does not conform,
// and a malformed /Lang is removed, which PDF/A, requiring no language,
// accepts.
func WithLanguage(lang string) RemediateOption {
	return func(o *remediateOpts) {
		o.lang = lang
	}
}

// WithAggressiveFixes enables fixers that may alter visible page content in
// exchange for better compliance. This includes stripping unknown content
// stream operators, clamping out-of-range integers, generating empty
// annotation appearances, re-encoding LZW streams as FlateDecode, and, at
// PDF/A-1, setting opaque the transparency flattening leaves wherever it is,
// not only where that alters nothing a reader sees (see
// [Writer.RemediatePDFA]).
func WithAggressiveFixes() RemediateOption {
	return func(o *remediateOpts) {
		o.preserveContent = false
	}
}

// WithFigureAltText sets the alternate text written into a Figure structure
// element that lacks the /Alt PDF/UA requires (ISO 14289-1 §7.3, ISO 14289-2
// §8.2.5.28.2). A processor cannot describe an image, so litho never fabricates
// alt text by default: it leaves the figure for a human. Supplying a string here
// fills missing /Alt in any mode; the string is the caller's own content, not a
// machine guess. Without it, [WithAggressiveFixes] removes each such Figure
// that encloses no content, which no alternate text could describe, and inserts
// a generic placeholder in the others to pass the mechanical presence check,
// which satisfies the validator but does not convey the image to a reader, so
// the document still needs human review. With it, every Figure keeps its place.
func WithFigureAltText(alt string) RemediateOption {
	return func(o *remediateOpts) {
		o.figureAlt = alt
	}
}

// WithDocumentID pins the 16-byte string of the trailer /ID that
// remediation mints when the source has none or a malformed one.
//
// Without it, remediation derives that string from the content: the first
// 16 bytes of a SHA-256 over the bytes of the document it repairs (the
// source, with the edits queued before it) and the options that shape the
// output (the profile, [WithLanguage], [WithAggressiveFixes],
// [WithFigureAltText], whether fonts are supplied, and whether
// [WithSystemFonts] searches the host's fonts). The same input and
// options then write the same bytes, and a change to either mints another
// /ID. A source whose /ID has a valid first string keeps it, since ISO
// 32000-1, 14.4 makes it the file's permanent identifier. An id of any other
// length is ignored and the derived /ID applies. Encryption ([Writer.Encrypt],
// [WithEncryption]) mints its own /ID and is not affected by this option.
// The slice is retained, not copied; leave it untouched until the
// remediation completes.
func WithDocumentID(id []byte) RemediateOption {
	return func(o *remediateOpts) {
		o.documentID = id
	}
}

// WithRegressionTolerance overrides [models.DefaultRegressionTolerance] for a
// single remediation call. Use tighter bounds for documents whose textual
// or visual integrity must be preserved byte-for-byte; use looser bounds
// when aggressive compliance outranks content fidelity.
func WithRegressionTolerance(tol models.RegressionTolerance) RemediateOption {
	return func(o *remediateOpts) {
		o.tolerance = tol
	}
}

// WithPDFUA makes [Writer.RemediatePDFA], [Writer.RemediateFacturX] and
// [Writer.RepairFacturX] remediate the document to the PDF/UA profile too, so
// that the output conforms to both standards and claims both, the PDF/A one
// through pdfaid and the PDF/UA one through pdfuaid (ISO 14289-1 and ISO
// 14289-2, 5). Neither ISO 19005 nor ISO 14289 forbids a file to conform to
// the other.
//
// The pair follows the PDF version each standard requires. PDF/UA-1 pairs
// with PDF/A-1, PDF/A-2 and PDF/A-3, Factur-X among them, and PDF/UA-2 with
// PDF/A-4. Any other pair returns [ErrIncompatibleProfiles]. A PDF/A level A
// is not required: PDF/A-2b and PDF/UA-1 pair. Every refusal of the PDF/A
// remediation applies to the pair: encryption ([ErrPDFAForbidsEncryption]),
// and cross-reference streams at PDF/A-1 ([ErrPDFA1ForbidsObjectStreams]).
//
// The remediation runs the PDF/UA engine first, then the PDF/A one, and
// alternates them for as long as each round still fixes something, up to four
// rounds against three for one profile. Every round judges its output against
// both profiles, so [models.RemediationReport.Residual] lists what the output
// leaves of either, and [models.Violation.Specification] tells them apart:
// ISO_14289_1, ISO_14289_2 and ISO_32005 name the PDF/UA violations, and every
// other specification, ISO_19005_1 to ISO_19005_4 among them, the violations
// of the PDF/A side. An empty Residual means the output conforms to both. The
// cost is one more validation per round, and one more round at most.
//
// The PDF/UA side needs the document's title and language as
// [Writer.RemediatePDFUA] does: what the document states, else what the
// caller states through [Writer.SetMetadata] and [WithLanguage]. PDF/A
// requires neither.
//
// An empty profile, the default, remediates to the PDF/A profile alone.
// [Writer.RemediatePDFUA] and [Writer.RemediateWTPDF] ignore the option.
func WithPDFUA(profile models.PDFUAProfile) RemediateOption {
	return func(o *remediateOpts) {
		o.pdfua = profile
	}
}

// BookmarkOptions configures bookmark handling for [Split] and [Merge].
// Pass to a write call via [WithBookmarks].
// Concurrent reads of a value are safe; a write needs synchronization.
type BookmarkOptions struct {
	// Handling selects the high-level strategy. Defaults to BookmarkUpdate.
	Handling models.BookmarkHandling

	// OrphanPolicy controls what happens to bookmarks for dropped pages
	// during Split. Defaults to OrphanDrop.
	OrphanPolicy models.OrphanPolicy
	// PromoteOrphanChildren promotes children of dropped bookmarks to the
	// dropped bookmark's level. Split promotes them only when [WithBookmarks]
	// is not given. Once it is, this field applies as set, so its zero value
	// false drops the children with their parent.
	PromoteOrphanChildren bool

	// WrapEachSource wraps each source's bookmarks under a per-source
	// container labeled by [BookmarkOptions.SourceLabels] (Merge only).
	WrapEachSource bool
	// SourceLabels provides custom labels for the WrapEachSource roots.
	// Missing entries fall back to "Document N".
	SourceLabels []string

	// Generation controls auto-generation when Handling is
	// BookmarkReconstruct or BookmarkMixed.
	Generation BookmarkGenerationOptions
}

// TextStamp defines a text overlay to stamp on pages.
// Concurrent reads of a value are safe; a write needs synchronization.
type TextStamp struct {
	// Text is the line to draw.
	Text string
	// X and Y position the stamp in points from the page's bottom-left
	// corner. When Rotation is non-zero, (X, Y) is the rotation origin.
	// With a Position, they move the stamp from it instead.
	X, Y float64
	// Position places the stamp against the center, an edge or a corner of
	// each page (see [models.StampPosition]). The zero value places it by X
	// and Y.
	Position models.StampPosition
	// FontSize is the text size in points; zero defaults to 12.
	FontSize float64
	// Opacity is 0.0-1.0 (1.0 = fully opaque). Zero means fully opaque.
	Opacity float64
	// Font selects the text font. The zero value uses [FontHelvetica].
	// Construct with one of the [FontHelvetica], [FontTimesRoman], ...
	// package variables, or with [NewTTFFont] to embed a custom TrueType
	// font.
	Font StampFont
	// Fonts offers the programs that draw Text when Font is a standard font
	// and Text holds a character outside WinAnsiEncoding, which such a font
	// cannot draw (see [FontSource]). The zero value offers none, and such a
	// Text fails with [ErrTextNotEncodable].
	Fonts FontSource
	// Color is the RGB fill color (0.0-1.0 components). Zero draws black.
	Color [3]float64
	// Rotation is the counter-clockwise rotation in degrees around (X, Y).
	Rotation float64
}

// StampFont identifies the font used by a [TextStamp]. Construct with one
// of the package-level [FontHelvetica], [FontTimesRoman], ... variables
// for the 14 standard PDF fonts (always available, no embedding required),
// or with [NewTTFFont] to embed a custom TrueType font.
// Concurrent reads of a value are safe; a write needs synchronization.
type StampFont struct {
	// name holds the /BaseFont name for standard fonts and the derived
	// PostScript name for custom fonts.
	name string
	// ttf holds the parsed bytes for a custom TTF. nil for standard fonts.
	ttf []byte
}

// Standard 14 PDF fonts. These are always available in conformant PDF
// viewers and do not need to be embedded.
var (
	FontHelvetica            = StampFont{name: "Helvetica"}
	FontHelveticaBold        = StampFont{name: "Helvetica-Bold"}
	FontHelveticaOblique     = StampFont{name: "Helvetica-Oblique"}
	FontHelveticaBoldOblique = StampFont{name: "Helvetica-BoldOblique"}
	FontTimesRoman           = StampFont{name: "Times-Roman"}
	FontTimesBold            = StampFont{name: "Times-Bold"}
	FontTimesItalic          = StampFont{name: "Times-Italic"}
	FontTimesBoldItalic      = StampFont{name: "Times-BoldItalic"}
	FontCourier              = StampFont{name: "Courier"}
	FontCourierBold          = StampFont{name: "Courier-Bold"}
	FontCourierOblique       = StampFont{name: "Courier-Oblique"}
	FontCourierBoldOblique   = StampFont{name: "Courier-BoldOblique"}
	FontSymbol               = StampFont{name: "Symbol"}
	FontZapfDingbats         = StampFont{name: "ZapfDingbats"}
)

// NewTTFFont returns a [StampFont] that embeds the given TrueType font
// bytes in the output PDF. The bytes are retained by the returned value,
// so callers may reuse them across multiple stamps. The font is validated
// (table directory + required tables) at call time; parse errors surface
// here rather than at write time. It returns ctx's error when ctx ends
// before the font is read.
func NewTTFFont(ctx context.Context, data []byte) (StampFont, error) {
	if len(data) < 12 {
		return StampFont{}, fmt.Errorf("%w: data too short (%d bytes)", ErrInvalidFont, len(data))
	}
	if err := mutations.ValidateTTFForStamp(ctx, data); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return StampFont{}, fmt.Errorf("validating the TrueType font: %w", ctxErr)
		}
		// Wrap with the public sentinel. ErrInvalidFont is documented as
		// covering data that is "too short or structurally invalid", but only
		// the length check above ever returned it: every parse failure came
		// back as a bare string or as the internal truetype sentinel, so a
		// caller could not match a malformed font with errors.Is. Measured
		// before the fix, four of five failure shapes were unmatchable.
		//
		// %v rather than %w, matching the boundary style in reader.go: it keeps
		// the pkg/internal error value out of the public chain while still
		// naming the cause in the message.
		return StampFont{}, fmt.Errorf("%w: %v", ErrInvalidFont, err)
	}
	// Copy to detach from caller-owned memory.
	cp := make([]byte, len(data))
	copy(cp, data)
	return StampFont{ttf: cp}, nil
}

// ImageStamp defines an image overlay. Data must be JPEG or PNG bytes, and
// is retained rather than copied: the stamp is drawn when
// [Writer.WriteTo] drains the queue, so leave the slice untouched until
// then.
// Concurrent reads of a value are safe; a write needs synchronization.
type ImageStamp struct {
	// Data is the raw image file contents.
	Data []byte
	// MimeType must be "image/jpeg" or "image/png".
	MimeType string
	// X and Y position the bottom-left of the image in points. With a
	// Position, they move the image from it instead.
	X, Y float64
	// Position places the image against the center, an edge or a corner of
	// each page (see [models.StampPosition]). The zero value places it by X
	// and Y.
	Position models.StampPosition
	// Width and Height set the target size in points. Zero for one means
	// "proportional to the other". Zero for both means "use the image's
	// natural pixel dimensions as points".
	Width, Height float64
	// Opacity is 0.0-1.0; zero treated as fully opaque.
	Opacity float64
	// Rotation is the counter-clockwise rotation in degrees around (X, Y).
	Rotation float64
}

// PDFStamp draws a page from another PDF document as a stamp.
// Values must not be shared across goroutines without synchronization.
type PDFStamp struct {
	// Source is the stamp document. The caller retains ownership and must
	// keep it valid until [Writer.WriteTo] is called.
	Source *Reader
	// Page is the 1-based source page number. Zero is treated as 1.
	Page int
	// X and Y position, in points, the bottom-left corner of the source page
	// as a viewer shows it: its crop box, turned by its /Rotate. With a
	// Position, they move the stamp from it instead.
	X, Y float64
	// Position places the source page against the center, an edge or a corner
	// of each page (see [models.StampPosition]). The zero value places it by X
	// and Y.
	Position models.StampPosition
	// Scale is the uniform scale factor. Zero is treated as 1.0.
	Scale float64
	// Opacity is 0.0-1.0; zero treated as fully opaque.
	Opacity float64
	// Rotation is the counter-clockwise rotation in degrees around (X, Y).
	Rotation float64
}

// Writer queues modifications against an open [Reader] and emits the
// result through [Writer.WriteTo]. Usage is:
//
//  1. Obtain a Reader with [Open] or [OpenFile].
//  2. Create a Writer with [NewWriter], and defer [Writer.Close].
//  3. Call any number of mutation methods (SetMetadata, RotatePages,
//     Encrypt, Sign, ...). Mutations are queued; nothing is written yet.
//  4. Optionally, remediate once, after every other edit (RemediatePDFA,
//     RemediatePDFUA, RemediateWTPDF, RemediateFacturX or RepairFacturX).
//  5. Call WriteTo exactly once. It drains the queue and produces the
//     output.
//
// A remediation is the last edit on a Writer. It writes the edits queued
// before it to a temp file and validates, repairs and measures that document,
// so its [models.RemediationReport] describes the output. After it, the Writer
// accepts [Writer.Sign], [Writer.Timestamp], [Writer.SetEditLabel],
// [Writer.WriteTo] and [Writer.Close], and refuses every other call that
// edits, a second remediation included, with [ErrEditAfterRemediation]:
// the refused call queues nothing, a method with an error return returns the
// refusal, and WriteTo returns the first refusal, whatever the method, and
// writes nothing. A remediation that fails leaves the Writer open to edits.
//
// A remediation writes its output to a temp file so it can revalidate it, in
// [os.TempDir] unless [NewWriter] was given [WithTempDir], and fails with
// [ErrRemediationUnverified] when it cannot. WriteTo streams that file to the
// destination and removes it, and a remediation that fails, is cancelled or
// panics removes it itself. A Writer that is remediated and never written
// keeps the file until [Writer.Close].
//
// A page, or a page tree node, written directly in a /Kids array, which ISO
// 32000-1, 7.7.3.2, Table 29 does not allow, gets an object number of its own
// before any edit reads the document, and the node listing it names it by
// reference: every edit reaches it as it reaches any other page, and every
// output but an unedited copy of the source carries the repaired tree.
//
// A Writer is single-use: create a new Writer for each distinct output.
// Method calls must be serialised; no Writer method is safe for
// concurrent use, Close included. The Writer never modifies the Reader it
// was built from (see [NewWriter]): other goroutines may read that Reader,
// and build other Writers on it, while the Writer runs.
type Writer struct {
	// reader is the document the Writer edits: source, until a remediation
	// writes the queued edits to a temp file or keeps a later round (see
	// [Writer.rebase]). It then reads that file, at basePath, which the
	// Writer owns and releases with [Writer.releaseBase]. source is the
	// Writer's own copy of the Reader it was built on (see [Reader.fork]),
	// never that Reader itself: the Writer edits the trailer and the cache of
	// the document it edits.
	reader    *Reader
	source    *Reader
	basePath  string
	mutations []mutation
	// foreignEncrypted names each call that took content from another
	// encrypted Reader, [Writer.InsertPages] or [Writer.StampPDF], for the
	// refusal of an output that would drop its encryption (see
	// [Writer.refuseDroppingForeignEncryption]). A remediation's rebase keeps
	// it: the pages it copied are in the file it rebased on.
	foreignEncrypted []string
	encryptCfg       *models.EncryptConfig
	decrypt          bool
	forceRewrite     bool
	trailerDirty     bool
	// encryptBy names the call that asked for encryptCfg, "Writer.Encrypt" or
	// the WithEncryption given to NewWriter, for the refusal of a remediation
	// that forbids it.
	encryptBy string
	// defaults are the options NewWriter was given, but for the encryption,
	// which it asks for as Encrypt does: WriteTo applies its own after them
	// (see [Writer.writeOptions]).
	defaults writeOpts
	// consumed is set once WriteTo produces output successfully. A second
	// WriteTo on the same Writer returns ErrWriterConsumed rather than
	// re-applying the already-drained mutation state.
	consumed bool
	// closed is set by Close. WriteTo, Redact and remediation refuse a
	// closed Writer with ErrWriterClosed.
	closed bool
	// tempDir is the directory the Writer's temp files go in, "" for
	// os.TempDir: WithTempDir passed to NewWriter, or the directory of the
	// Pipeline the Writer serves.
	tempDir string
	// rewriteOverrides holds per-object replacements produced during
	// remediation and redaction, keyed by source object number. They are
	// forwarded to the full-rewrite copier so the renumbered output reflects
	// the patched data instead of the original. A redaction starts from the
	// ones already here, so a later redaction builds on an earlier one
	// instead of discarding it.
	rewriteOverrides map[int]ast.PdfObject
	// folded counts the queued mutations, from the first, whose edits
	// rewriteOverrides already holds. A redaction replays the mutations queued
	// before it, so that it reads the document as staged, and keeps what they
	// staged in its overrides. Only the mutations after these are applied on
	// top of the overrides: applying one again repeats an edit that need not
	// be idempotent, and a stamp was drawn twice. They stay queued all the
	// same, since a redaction that refuses puts the Writer back as it was.
	folded          int
	signer          plugins.Signer
	timestamp       *timestampOpts
	signOpts        signOpts
	requiredVersion string

	// editLabel is the label [Writer.SetEditLabel] set, which every edit
	// queued from then on carries. signLabel and timestampLabel are the labels
	// in effect when [Writer.Sign] and [Writer.Timestamp] were last called,
	// which a failure of the signature or of the timestamp reports (see
	// [EditError]).
	editLabel      string
	signLabel      string
	timestampLabel string

	// remediation names the remediation method that ran on the Writer, ""
	// until one succeeds. From then on the Writer accepts Sign, WriteTo and
	// Close alone (see [Writer.refuseAfterRemediation]). pdfaClause is the ISO
	// 19005 clause that forbids encrypting what that remediation produced, ""
	// when its profile is not a PDF/A one, and accessibilityClause the ISO
	// 14289 clause that requires an encryption of it to permit extraction for
	// accessibility, "" when its profile states none. xrefStreamClause is the
	// ISO 19005 clause that forbids a cross-reference stream in it, "" when its
	// profile permits one. refused is the first call refused after it, which
	// WriteTo returns.
	remediation         string
	pdfaClause          string
	accessibilityClause string
	xrefStreamClause    string
	refused             error

	// redactions records the regions of every successful [Writer.Redact]
	// call, in call order, and redactedTokens the needles of the text they
	// removed (see mutations.RedactionNeedles). WriteTo re-checks the fully
	// composed output against them, because a stage queued before or after
	// Redact can rebuild content from the source document and restore what
	// Redact removed.
	redactions     [][]models.RedactRegion
	redactedTokens []string
	// redactionTolerances records, per successful non-strict Redact call, the
	// copies on other pages it reported rather than refused, so WriteTo
	// tolerates them too (see [redactionTolerance]).
	redactionTolerances []redactionTolerance
	// redactionCopies runs parallel to redactions: the images each call
	// blanked in a copy rather than in place, nil when none. A stage that
	// rebuilds a page from the source content paints the image again, and no
	// token scan sees it, so WriteTo checks for it (see
	// [Writer.copiedImagesRestored]).
	redactionCopies []map[int]bool
	// redactionClips runs parallel to redactions: whether each call kept the
	// annotations that paint nothing reaching outside its regions, as it does
	// unless [WithoutRedactionAnnotationClipping]. Applying its regions again
	// at write time has to do the same, or a link it cut, which meets the
	// regions at their edge, refuses.
	redactionClips []bool
	// redactionOutlines runs parallel to redactions: how each call selected
	// glyphs by their outlines ([WithRedactionGlyphOutlines]), nil for by
	// their advance boxes, so WriteTo applies its regions again with the same
	// selection.
	redactionOutlines []*redactGlyphOutlines

	// droppedSignatures lists the signatures the writes that produce the
	// output left out, each a full rewrite (see [Writer.DroppedSignatures]). A
	// remediation writes its output before WriteTo, so the record outlives
	// one write; a remediation or a WriteTo that fails puts it back as it was.
	droppedSignatures droppedRecord

	// compactionSkipped records that the write [Writer.WriteTo] is running
	// was asked for compaction and appended an incremental update, which
	// carries none (see [WithCompactionSkipped]).
	compactionSkipped bool

	// preSerializedPath is the path to a temp file holding the fully
	// serialized PDF when remediation pre-serializes for accurate
	// residual validation. When set, WriteTo streams from this file
	// instead of re-serializing, then removes it. Close removes it too,
	// unless it is the file at basePath, which only releaseBase removes. A
	// signature, an encryption, or a serialization-shaping write option is not
	// in the file (see [Writer.writeTempFile]), and WriteTo re-serializes so
	// it is not silently dropped.
	preSerializedPath string

	// intermediate is set when source is a file a [Pipeline] wrote between
	// two of its stages, which no caller holds (see
	// [Writer.rewritesForOptions]).
	intermediate bool

	// recolor is the colour conversion engine [Writer.ConvertColors] runs,
	// nil for the built-in one, [recolorDocument]. Tests set it to drive the
	// API around an engine of their own.
	recolor recolorEngine
}

// rewritesForOptions reports whether the write cfg selects must be a full
// rewrite for the options that shape a full rewrite alone to apply: the
// compaction options and [WithVersion].
//
// Packing, dedup and image recompression run on a full rewrite only, and
// WithVersion sets the header a full rewrite writes. An incremental update
// keeps the bytes of the document the Writer edits, header included, which is
// right for the caller's own file: an update appends to it (ISO 32000-1,
// 7.5.6) and every signature it carries survives. It is wrong when that
// document is a file litho wrote for the Writer, a remediation round's output
// at basePath or a [Pipeline] intermediate: no caller holds those bytes, so
// the output carried them uncompacted, under the header litho wrote them with,
// and the options were dropped with only a Debug line, a signature's update
// included. Such a file that still carries a signature keeps the update, since
// a rewrite would drop the signature (ISO 32000-1, 12.8.1) for a saving the
// caller did not trade it for.
func (w *Writer) rewritesForOptions(ctx context.Context, cfg writeOpts) bool {
	shapes := cfg.compacts() || cfg.version != ""
	if !shapes || cfg.fullRewrite || (w.basePath == "" && !w.intermediate) {
		return false
	}
	return !mutations.HasSignedSignatures(ctx, w.reader.doc)
}

// mutation is a deferred modification applied during WriteTo.
type mutation struct {
	apply mutations.MutationFunc
	// pageSource is the document an insertion copies pages from, nil for
	// every other edit. The output declares at least its version (see
	// [Writer.InsertPages]).
	pageSource *document.Document
	// method names the Writer method that queued the edit, and label is the
	// label in effect then (see [Writer.SetEditLabel]). A failure of apply
	// reports both (see [EditError]).
	method string
	label  string
}

// queue appends m, which the Writer method named method queues, under the
// label in effect.
func (w *Writer) queue(method string, m mutation) {
	m.method = method
	m.label = w.editLabel
	w.mutations = append(w.mutations, m)
}

// run applies m and reports a failure as the [EditError] of the call that
// queued it. index is m's position in the queue, which only the Debug log
// records: a caller cannot map it back to a call, since a remediation clears
// the queue it writes out, a Split or a Merge stage starts another Writer, and
// one call may queue more than one edit. A cancellation is no failure of the
// edit and is returned as it is.
func (m mutation) run(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, index int) error {
	err := m.apply(ctx, alloc, doc)
	if err == nil {
		return nil
	}
	doc.Logger.Debug("edit failed",
		slog.Int("index", index),
		slog.String("method", m.method),
		slog.String("label", m.label),
		slog.Any("err", err),
	)
	if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		return err
	}
	return &EditError{Label: m.label, Method: m.method, Err: err}
}

// pageSources returns the documents the queued insertions copy pages from,
// in queue order, those a redaction folded in included: their pages are in the
// output all the same.
func (w *Writer) pageSources() []*document.Document {
	var docs []*document.Document
	for _, m := range w.mutations {
		if m.pageSource != nil {
			docs = append(docs, m.pageSource)
		}
	}
	return docs
}

// unfoldedMutations returns the queued mutations whose edits the rewrite
// overrides do not hold yet, the ones a stage building on the overrides still
// has to apply (see [Writer.folded]).
func (w *Writer) unfoldedMutations() []mutation {
	return w.mutations[w.folded:]
}

// NewWriter creates a single-use [Writer] that queues mutations
// against r. Release the Writer with [Writer.Close] and close r with
// [Reader.Close] after the Writer has finished.
//
// The Writer never modifies r. It edits a copy of r's document that shares
// only what r fixed when it opened, so reads through r may go on while the
// Writer is active, from any goroutine, and any number of Writers may be built
// on one Reader and run at once. r reports afterwards what it reported
// before. The copy reads r's file, so r must stay open until the Writer has
// finished.
//
// The options are defaults for [Writer.WriteTo]: it writes as if they came
// before its own, so an option passed to WriteTo overrides the same setting
// given here. [WithEncryption] asks for the encryption as [Writer.Encrypt]
// does, so a later Encrypt replaces it as well, and a remediation that forbids
// it refuses it as it refuses Encrypt. [WithTempDir] also places the temp
// files a remediation writes. [WithBookmarks] shapes [Split] and [Merge] alone
// and has no effect on a Writer.
func NewWriter(r *Reader, opts ...WriteOption) *Writer {
	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	w := newWriterOn(r.fork())
	w.tempDir = cfg.tempDir
	if cfg.encrypt != nil {
		w.askEncryption(*cfg.encrypt, "WithEncryption given to NewWriter")
		cfg.encrypt = nil
	}
	w.defaults = cfg
	return w
}

// writeOptions returns the options a write by [Writer.WriteTo] parses: the
// ones [NewWriter] was given, then opts, so an option in opts overrides the
// same setting given to NewWriter. Every parse starts from the zero
// [writeOpts], and the first option puts NewWriter's settings in it.
func (w *Writer) writeOptions(opts []WriteOption) []WriteOption {
	defaults := w.defaults
	merged := make([]WriteOption, 0, len(opts)+1)
	merged = append(merged, func(o *writeOpts) { *o = defaults })
	return append(merged, opts...)
}

// newWriterOn returns a Writer that edits r itself rather than a copy of it.
// r must be a reader no other goroutine reads, such as one litho opened over a
// temp file it wrote: a Writer writes its staged edits into the document it
// edits (see [NewWriter]).
func newWriterOn(r *Reader) *Writer {
	return &Writer{reader: r, source: r}
}

// Close removes the temp file a remediation left for [Writer.WriteTo] to
// stream, when WriteTo has not consumed it, and closes the reader the Writer
// opened over it. It does not close the Writer's [Reader].
//
// Close is idempotent and safe after WriteTo, which already removed the file,
// so defer it right after [NewWriter]. After Close, WriteTo, [Writer.Redact]
// and the remediation methods return [ErrWriterClosed]. Like every Writer
// method, Close must not run concurrently with another call on the same
// Writer.
//
// The error reports a temp file that could not be removed. The Writer is
// closed either way.
func (w *Writer) Close() error {
	w.closed = true
	return errors.Join(w.releasePreSerialized(), w.releaseBase())
}

// releasePreSerialized removes the remediation output WriteTo would stream,
// if any, and forgets it, so WriteTo re-serializes the queued state instead.
// A file already gone is not an error. The file the Writer edits stays: it is
// the document that re-serialization reads, and [Writer.releaseBase] removes
// it.
func (w *Writer) releasePreSerialized() error {
	path := w.preSerializedPath
	if path == "" {
		return nil
	}
	w.preSerializedPath = ""
	if path == w.basePath {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing remediation temp file: %w", err)
	}
	return nil
}

// rebase makes next, a reader over a temp file at path that litho wrote from
// the Writer, the document the Writer edits, and releases the file it edited
// before, if it owned one.
//
// Two files take that place. A remediation writes the edits queued before it
// to one and judges and repairs that document (see [Writer.materialize]). A
// remediation round after the first repairs a reopened copy of the previous
// round's output, in that file's object numbers, which a full rewrite has
// renumbered, so its repairs cannot join the overrides the Writer keeps in its
// document's numbers: they exist only in the round's output, which WriteTo
// serializes afresh when a signature, an encryption or a write option makes
// the streamed file stale, and after a failed write.
//
// The file already holds every edit the Writer queued, its overrides and its
// trailer, so none of them stays queued, where they would be applied a second
// time. The flags that decide how the output is written stay, and so do the
// redactions, which WriteTo checks the output against.
func (w *Writer) rebase(next *Reader, path string) error {
	prev, prevPath := w.reader, w.basePath
	w.reader, w.basePath = next, path
	w.mutations = nil
	w.rewriteOverrides = nil
	w.folded = 0
	w.trailerDirty = false
	if prevPath == "" {
		return nil
	}
	return releaseOwnedReader(prev, prevPath)
}

// releaseBase closes the reader over the remediation output the Writer edits,
// removes the file and gives the Writer back its source [Reader]. A Writer
// editing its source has nothing to release.
func (w *Writer) releaseBase() error {
	if w.basePath == "" {
		return nil
	}
	base, path := w.reader, w.basePath
	w.reader, w.basePath = w.source, ""
	if w.preSerializedPath == path {
		w.preSerializedPath = ""
	}
	return releaseOwnedReader(base, path)
}

// releaseOwnedReader closes r, a reader litho opened over the temp file at
// path, and removes the file. A file already gone is not an error.
func releaseOwnedReader(r *Reader, path string) error {
	var errs []error
	if err := r.Close(); err != nil {
		errs = append(errs, fmt.Errorf("closing the remediation output: %w", err))
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, fmt.Errorf("removing remediation temp file: %w", err))
	}
	return errors.Join(errs...)
}

// refuseAfterRemediation refuses call, a Writer method, once a remediation has
// run on the Writer, and returns nil before. A remediation's report describes
// the output only when nothing edits the document after it, so a remediated
// Writer accepts Sign, WriteTo and Close alone.
//
// The refusal is recorded as well as returned. A method with no error return
// cannot hand it back, and a caller can drop one that is returned, so WriteTo
// returns the first refusal recorded and writes nothing: the output never goes
// out without an edit the caller asked for.
func (w *Writer) refuseAfterRemediation(call string) error {
	if w.remediation == "" {
		return nil
	}
	err := fmt.Errorf("%w: Writer.%s after Writer.%s", ErrEditAfterRemediation, call, w.remediation)
	if w.refused == nil {
		// WriteTo may run far from the refused call, in a later pipeline
		// stage, so the record names it as an edit that failed does.
		w.refused = &EditError{Label: w.editLabel, Method: call, Err: err}
	}
	return err
}

// SetEditLabel labels the edits queued on the Writer from now on. An edit that
// fails when the Writer applies it reports the label in its [EditError], so a
// caller that queues edits from several places can tell which of them queued
// it. An empty label clears it.
//
// The label covers every method that queues an edit, and [Writer.Sign] and
// [Writer.Timestamp], which record the label in effect when they are called.
// An edit keeps the label it was queued under: a later call changes the label
// of later edits only. A [Pipeline] stage given [WithEditLabel] sets the label
// of its Writer for the stage's closure and clears it after.
func (w *Writer) SetEditLabel(label string) {
	w.editLabel = label
}

// createTemp creates a temp file named after pattern in the Writer's temp
// directory ([os.TempDir] unless [WithTempDir] or a [Pipeline] set one).
func (w *Writer) createTemp(pattern string) (*os.File, error) {
	return os.CreateTemp(w.tempDir, pattern)
}

// writeTempFile serializes what src queues into a new temp file named after
// pattern in w's temp directory and returns its path.
//
// The file is never signed, even when [Writer.Sign] was called before the
// remediation that writes it. It is what the remediation measures and
// revalidates, and [Writer.WriteTo] signs afresh, so signing it ran the
// caller's [plugins.Signer] once per probe for nothing. It also sent the probe
// through the signing path, which then left out every repair, so the
// remediation judged the unrepaired document.
//
// Nor is it encrypted, even when [Writer.Encrypt] was called before the
// remediation: [Writer.WriteTo] encrypts afresh, as it does for
// [WithEncryption]. Encrypted, the file could not be reopened under a user
// password, and a remediation queued after Encrypt failed as broken; and the
// output of a later round, which is never encrypted, was streamed as if it
// were, silently unprotected.
//
// A file that cannot be created, written or closed is an error of the
// environment, not of the document, and comes back wrapping
// [ErrRemediationUnverified]; a failure of the serialization itself comes back
// as it is. Either way the file is removed, and so it is when the
// serialization panics: the panic boundary of the public method turns the
// panic into an error, and the file used to stay in the temp directory for
// good. Remediation used to treat a temp file it could not create as a reason
// to skip its checks, and returned the report the engine drew up before any
// output existed as a success.
func (w *Writer) writeTempFile(ctx context.Context, src *Writer, pattern string) (string, error) {
	f, err := w.createTemp(pattern)
	if err != nil {
		return "", fmt.Errorf("%w: creating a temp file: %w", ErrRemediationUnverified, err)
	}
	path := f.Name()
	logger := w.reader.doc.Logger
	written, closed := false, false
	defer func() {
		if written {
			return
		}
		if !closed {
			if closeErr := f.Close(); closeErr != nil {
				logger.Debug("remediate: closing an unfinished temp file failed",
					slog.String("path", path), slog.Any("err", closeErr))
			}
		}
		removeTempFile(logger, path)
	}()
	tf := &tempFileWriter{f: f}
	encrypt := src.encryptCfg
	src.encryptCfg = nil
	// A scratch file is not the caller's output: the write that is decides
	// on the signatures it drops (see [WithSignatureRemoval]).
	writeErr := src.writeToInternal(ctx, tf, nil, WithSignatureRemoval(), withDroppedDeferred(), inTheClear())
	src.encryptCfg = encrypt
	closeErr := f.Close()
	closed = true

	switch {
	case tf.err != nil:
		return "", fmt.Errorf("%w: writing %s: %w", ErrRemediationUnverified, path, tf.err)
	case writeErr != nil:
		return "", writeErr
	case closeErr != nil:
		return "", fmt.Errorf("%w: closing %s: %w", ErrRemediationUnverified, path, closeErr)
	}
	written = true
	return path, nil
}

// tempFileWriter passes writes on to a temp file and keeps the first error the
// file returns, so a failure of the file is told apart from one of the
// serialization writing into it.
type tempFileWriter struct {
	f   *os.File
	err error
}

// Write implements [io.Writer].
func (t *tempFileWriter) Write(p []byte) (int, error) {
	n, err := t.f.Write(p)
	if err != nil && t.err == nil {
		t.err = err
	}
	return n, err
}

// SetMetadata sets or replaces document Info dictionary fields. Empty fields
// in meta are skipped (the existing value is preserved). The mutation is
// queued and applied when [Writer.WriteTo] is called.
func (w *Writer) SetMetadata(meta models.Metadata) {
	if w.refuseAfterRemediation("SetMetadata") != nil {
		return
	}
	w.queue("SetMetadata", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			return mutations.SetMetadata(ctx, alloc, doc, meta)
		},
	})
	// A document that carries XMP duplicates these values there, and leaving
	// the packet alone left it asserting the old title: a conformance defect
	// wherever the two are required to agree (ISO 19005-2/3, 6.6.3), and
	// misleading everywhere else, since most readers prefer XMP. Queued as a
	// second mutation rather than folded into the first because the
	// synchronisation lives in the remediation package, which imports
	// mutations and so cannot be imported by it.
	w.queue("SetMetadata", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			// The fix list is for a remediation report; a plain metadata edit
			// has nowhere to show it.
			_, err := remediation.SyncXMPWithDocInfo(ctx, alloc, doc)
			return err
		},
	})
}

// ClearMetadata removes all document metadata: the /Info dictionary is emptied
// and the catalog /Metadata stream (XMP) is removed. Forces a full rewrite.
// The mutation is queued and applied when [Writer.WriteTo] is called.
func (w *Writer) ClearMetadata() {
	if w.refuseAfterRemediation("ClearMetadata") != nil {
		return
	}
	w.forceRewrite = true
	w.queue("ClearMetadata", mutation{
		apply: mutations.ClearMetadata,
	})
}

// RotatePages sets the /Rotate value for the given 1-based page numbers,
// which name the Reader's pages (see [Writer]). If no pages are specified,
// every page the Writer holds when the rotation is queued is rotated: pages
// inserted on it before are included, pages deleted on it before are not.
// Rotation must be a multiple of 90 and is written folded into 0, 90, 180 or
// 270, so -90 becomes 270. Any other value returns [ErrInvalidRotation] at
// once. The mutation is queued and applied when [Writer.WriteTo] is called,
// which returns [ErrInvalidPageNumber] and writes nothing when a page named
// lies outside the Reader's pages.
func (w *Writer) RotatePages(rotation int, pages ...int) error {
	if err := w.refuseAfterRemediation("RotatePages"); err != nil {
		return err
	}
	if rotation%90 != 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidRotation, rotation)
	}
	w.queue("RotatePages", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			return mutations.RotatePages(ctx, alloc, doc, resolvedPages, rotation, pages)
		},
	})
	return nil
}

// DeletePages removes the specified 1-based pages from the document.
// Forces a full rewrite. The mutation is queued and applied when
// [Writer.WriteTo] is called.
//
// Returns [ErrEmptyPageList] when no pages are given. This is the only page
// operation that refuses an empty list: [Writer.RotatePages] and the three
// stamps document an empty list as every page the Writer holds, and
// [Writer.InsertPages] as every page of its source, which deletion cannot mean
// because it would leave no document.
//
// The pages named are the Reader's. A deletion queued after an
// insertion keeps the inserted pages, and one queued after another deletion
// keeps what that one removed out. It may name every page of the Reader when
// an insertion queued before it leaves the document a page; [Writer.WriteTo]
// refuses a deletion that leaves none with [ErrNoPageLeft].
//
// The pages kept show the labels they displayed (ISO 32000-1, 12.4.2).
//
// [Writer.WriteTo] reports [ErrPageDeletionIncomplete] when the document's
// structure tree nests deeper than the page prune can walk. Elements below that
// bound keep the deleted page alive through their /Pg, so the output would
// carry the page's content while reporting one fewer page. Nothing is written
// in that case.
func (w *Writer) DeletePages(pages ...int) error {
	if err := w.refuseAfterRemediation("DeletePages"); err != nil {
		return err
	}
	if len(pages) == 0 {
		return ErrEmptyPageList
	}
	w.forceRewrite = true
	w.queue("DeletePages", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			if err := mutations.DeletePages(ctx, alloc, doc, resolvedPages, pages); err != nil {
				// Translate at the boundary so a caller can match the refusal
				// with errors.Is without importing pkg/internal.
				if errors.Is(err, mutations.ErrPagePruneIncomplete) {
					return fmt.Errorf("%w: %w", ErrPageDeletionIncomplete, err)
				}
				return err
			}
			return nil
		},
	})
	return nil
}

// InsertPages inserts pages from source at the given 0-based position in
// the document. Position 0 inserts before the first page; position equal
// to the current page count appends. If sourcePages is empty, all pages
// from source are inserted. Forces a full rewrite. The mutation is queued
// and applied when [Writer.WriteTo] is called.
//
// Insertions and deletions queued on one Writer build on each other, and pos
// names a place among the Reader's pages, as page numbers do.
// The pages go before the first of the Reader's pages from pos on that an
// earlier deletion kept, after the pages an earlier insertion put there, and
// at the end when no such page is left.
//
// The inserted pages join the document as a later source's pages join a
// [Merge]:
//
//   - The form fields their widgets present join the document's interactive
//     form, which is created when the document has none. A field keeps its
//     name when the form already uses it: fields with one fully qualified name
//     are one field (ISO 32000-1, 12.7.3.2), so its widgets on the inserted
//     pages and those already in the document show one value. A page moved
//     within its own document, inserted and then deleted from where it was,
//     keeps its widgets in the fields they presented.
//   - A signed signature field is left out of the form, since its digest
//     covers bytes of the source file the document does not hold (ISO
//     32000-1, 12.8.1). Its widget's appearance is drawn into the page
//     content, as [Writer.FlattenForm] draws one, and the widget removed, so
//     the page looks as it did. The drawing is tagged under the structure
//     element that enclosed the widget when the pages bring their structure,
//     and marked as an artifact in a tagged document they bring none to. A
//     widget a viewer does not display, or with no area as an invisible
//     signature has, goes without drawing. An unsigned signature field signs
//     nothing and is listed like any other field.
//   - The structure elements describing the inserted pages (ISO 32000-1,
//     14.7) join the document's structure tree, before the elements of the
//     pages that follow them, as a later source's join a [Merge]'s: into the
//     document's Document element when both roots hold one (ISO 14289-2,
//     8.2.5.2), their structure keys numbered after the document's, and a
//     structure type, class or element identifier the document defines
//     otherwise renamed. A document with no structure tree gets one holding
//     the inserted pages' elements. Pages from a source with none join a
//     tagged document outside its tree, and so do pages of any source when the
//     document's /ParentTree or /IDTree cannot be read whole, which leaves its
//     tree as it was.
//   - The header declares at least the version source declares, and a
//     catalog /Version the document carries is raised to the version source
//     reads as ([Reader.Version]), so pages from a PDF 2.0 source never land
//     in a file declaring less (ISO 32000-1, 7.5.2). [WithVersion] names a
//     version the insertion can only raise.
//   - Every page keeps the label it displayed (ISO 32000-1, 12.4.2), the
//     document's pages and the inserted ones alike, the pages of a document
//     with no page labels showing their page numbers in it. A document and a
//     source with none give a document with none.
//   - A source page sourcePages names more than once is a page of the
//     document each time, a page object with annotations and structure
//     elements of its own, as a page [Split] names again is.
//
// InsertPages reads a copy of source's document, as [Split] does, so source is
// left as it was and other goroutines may read it meanwhile. source must stay
// open until [Writer.WriteTo] returns.
//
// A source that is encrypted makes [Writer.WriteTo] fail with
// [ErrEncryptionDropped], as [Merge] does, unless the caller says what the
// output carries: a new encryption ([Writer.Encrypt], [WithEncryption]) or
// none ([Writer.RemoveEncryption], [WithEncryptionRemoval]). The output keeps
// the encryption of the Writer's document at most, never the source's, so
// this holds whether the Writer's document is encrypted or not.
func (w *Writer) InsertPages(pos int, source *Reader, sourcePages ...int) error {
	if err := w.refuseAfterRemediation("InsertPages"); err != nil {
		return err
	}
	if source == nil {
		return ErrNilSource
	}
	// The pages are copied from a copy of source's document, as Split and
	// Merge copy theirs, so a page source writes directly in /Kids is
	// numbered there (see [Writer.promotePageTree]) and never in source.
	source = source.fork()
	w.forceRewrite = true
	w.takesFrom("InsertPages", source)
	w.queue("InsertPages", mutation{
		pageSource: source.doc,
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			targetPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving target pages: %w", err)
			}
			if err := source.doc.PromoteDirectKids(ctx); err != nil {
				return fmt.Errorf("numbering the source pages written in /Kids: %w", err)
			}
			srcPages, err := source.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving source pages: %w", err)
			}
			return mutations.InsertPages(ctx, alloc, doc, targetPages, pos, source.doc, srcPages, sourcePages)
		},
	})
	return nil
}

// SetBookmarks replaces the document outline with the given bookmarks.
// The mutation is queued and applied when [Writer.WriteTo] is called.
//
// Every bookmark, nested ones included, needs a title and a page from 1 to the
// page count of the Reader the Writer was built on. An outline item opens a
// destination on a page of the document (ISO 32000-1, 12.3.3 and 12.3.2), and
// an item naming no page reads back with page 0 and opens nothing. WriteTo
// returns [ErrInvalidPageNumber] for a page outside that range and
// [ErrEmptyText] for an empty title, each wrapped with the bookmark's position
// and title, the page number and the page count, and writes nothing.
func (w *Writer) SetBookmarks(bookmarks []models.Bookmark) {
	if w.refuseAfterRemediation("SetBookmarks") != nil {
		return
	}
	w.queue("SetBookmarks", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages for bookmarks: %w", err)
			}
			if err := checkBookmarks(bookmarks, len(resolvedPages), ""); err != nil {
				return err
			}
			return mutations.SetBookmarks(ctx, alloc, doc, resolvedPages, bookmarks)
		},
	})
}

// checkBookmarks refuses a bookmark of bookmarks, or of their children, with
// an empty title or a page outside 1..pages. path is the position of the
// level in the outline, "" for the top one, and the refusal names the
// bookmark's position as 1-based indexes joined by periods ("2.1" is the first
// child of the second bookmark).
func checkBookmarks(bookmarks []models.Bookmark, pages int, path string) error {
	for i, b := range bookmarks {
		pos := strconv.Itoa(i + 1)
		if path != "" {
			pos = path + "." + pos
		}
		if b.Title == "" {
			return fmt.Errorf("%w: bookmark %s has an empty title", ErrEmptyText, pos)
		}
		if b.PageNumber < 1 || b.PageNumber > pages {
			return fmt.Errorf("%w: bookmark %s %q names page %d, and the document has %d pages", ErrInvalidPageNumber, pos, b.Title, b.PageNumber, pages)
		}
		if err := checkBookmarks(b.Children, pages, pos); err != nil {
			return err
		}
	}
	return nil
}

// GenerateBookmarks auto-detects headings in the document and queues a
// mutation that replaces the outline with the generated bookmark tree.
// The merge mode controls whether existing bookmarks are preserved. The
// mutation is queued and applied when [Writer.WriteTo] is called.
//
// The existing bookmarks are the outline an earlier edit on the Writer set,
// when one did, and the Reader's otherwise. The headings are detected in the
// pages the Writer holds when GenerateBookmarks is queued: a page inserted
// before it is read, and a page deleted before it yields no bookmark. A page of
// the Reader is read as [Reader.GenerateBookmarks] reads it, so content
// stamped or redacted on it on the same Writer is not read. [Writer.WriteTo]
// returns [ErrInvalidBookmarkOptions] and writes nothing when a field of opts
// is out of range.
func (w *Writer) GenerateBookmarks(opts BookmarkGenerationOptions, mode models.BookmarkMergeMode) {
	if w.refuseAfterRemediation("GenerateBookmarks") != nil {
		return
	}
	w.queue("GenerateBookmarks", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			if err := opts.validate(); err != nil {
				return err
			}
			readerPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages for bookmarks: %w", err)
			}
			resolvedPages := mutations.StagedPages(ctx, alloc, doc, readerPages)
			generated, err := w.stagedHeadings(ctx, alloc, doc, readerPages, resolvedPages, opts)
			if err != nil {
				return fmt.Errorf("generating bookmarks: %w", err)
			}
			if len(generated) == 0 {
				return nil
			}

			final := generated
			switch mode {
			case models.BookmarkReplace:
				// nothing to merge
			case models.BookmarkPrepend, models.BookmarkAppend:
				// The outline an earlier edit queued is the existing one, and
				// reading the Reader's instead wrote over it.
				existing, staged := mutations.StagedBookmarks(ctx, alloc, doc, resolvedPages)
				if !staged {
					existing, err = w.reader.Bookmarks(ctx)
					existing = renumberBookmarks(existing, readerPages, resolvedPages)
				}
				if err == nil && len(existing) > 0 {
					if mode == models.BookmarkPrepend {
						merged := make([]models.Bookmark, 0, len(generated)+len(existing))
						merged = append(merged, generated...)
						merged = append(merged, existing...)
						final = merged
					} else {
						merged := make([]models.Bookmark, 0, len(existing)+len(generated))
						merged = append(merged, existing...)
						merged = append(merged, generated...)
						final = merged
					}
				}
			}

			return mutations.SetBookmarks(ctx, alloc, doc, resolvedPages, final)
		},
	})
}

// AutoTag synthesizes a logical structure tree (a tagged PDF) for an untagged
// document. The change is applied when [Writer.WriteTo] is called.
//
// AutoTag classifies each page's content into headings, paragraphs, lists,
// tables and figures in reading order. It marks the content, tagging it and
// artifacting running headers, footers, page numbers and the rest. It wires
// the catalog /StructTreeRoot and /MarkInfo.
//
// AutoTag produces the structure and marked content only. It does not set the
// document language, title, or the PDF/UA identifier, which other operations
// own. Pair it with [Writer.RemediatePDFUA], or set those explicitly, for full
// PDF/UA conformance.
//
// It tags the document as the edits queued before it leave it, as every edit
// does. Queue it before a remediation, which then judges the tagged document.
// After a remediation it is refused with [ErrEditAfterRemediation]. It tags the
// pages the Writer holds when it is queued, a page inserted before it included
// and a page deleted before it left out.
//
// It leaves some documents alone by design. The returned
// [models.AutoTagReport] says so in Skipped once the edit is applied. The
// skipped documents are:
//
//   - An already-tagged document ([ErrAutoTagAlreadyTagged]).
//   - One whose content is already marked, since marking it again would nest or
//     cross the existing sequences ([ErrAutoTagMarkedContent]).
//   - One whose content cannot be read ([ErrAutoTagUnreadableContent]).
//   - One with nothing to tag ([ErrAutoTagNothingToTag]).
//   - One that would take more than 524,288 structure elements, which are
//     5,000 dense pages ([ErrAutoTagTooManyElements]).
//
// A content stream several pages name, such as a letterhead, stays one stream
// that they share, as long as they mark it alike.
//
// Marked content includes the /Artifact sequence a stamp wraps its content in.
// Queue AutoTag before a stamp to tag the document.
//
// The report is filled when the edit is applied rather than complete on
// return. Whether AutoTag tags depends on the document the edits queued before
// it produce, which only applying them decides. A caller that does not need the
// report calls AutoTag as a statement and ignores it.
func (w *Writer) AutoTag() *models.AutoTagReport {
	report := &models.AutoTagReport{}
	if w.refuseAfterRemediation("AutoTag") != nil {
		return report
	}
	w.queue("AutoTag", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			// A redaction and a remediation apply the queued edits before
			// WriteTo does, and one that fails leaves them queued, so the edit
			// can run more than once. Each run describes the document it saw,
			// so it starts from an empty report.
			*report = models.AutoTagReport{}
			res, err := tagging.AutoTag(ctx, alloc, doc)
			if err != nil {
				return fmt.Errorf("auto-tagging: %w", err)
			}
			for _, d := range res.Descriptions {
				doc.Logger.Debug("auto-tag", slog.String("detail", d))
			}
			*report = models.AutoTagReport{Applied: true, Skipped: res.Skipped, Page: res.Page}
			return nil
		},
	})
	return report
}

// Encrypt applies password-based encryption to the output document.
// Forces a full rewrite since every string and stream must be
// encrypted. It replaces the encryption [NewWriter] was given, and
// [WithEncryption] passed to [Writer.WriteTo] replaces it.
//
// An encrypted output is not byte-reproducible: two writes of the same input
// with the same passwords write different bytes. The security handler draws
// its randomness where the cryptography requires it: the file key, salts and
// /Perms padding of AES-256 (ISO 32000-2, 7.6.4.4.7 to 7.6.4.4.9), the
// initialization vector of every AES string and stream (ISO 32000-1, 7.6.2),
// and the trailer /ID. The first /ID string is the only per-file input to the
// RC4 and AES-128 file key (ISO 32000-1, 7.6.3.3, Algorithm 2), so it stays
// random where remediation derives its /ID from the content
// ([WithDocumentID]): a value derived from anything less than the whole
// plaintext output would give two different outputs under one password the
// same key, and under RC4 the same keystream.
func (w *Writer) Encrypt(cfg models.EncryptConfig) {
	if w.refuseAfterRemediation("Encrypt") != nil {
		return
	}
	w.askEncryption(cfg, "Writer.Encrypt")
}

// askEncryption makes cfg the encryption of the output and forces the full
// rewrite it needs. by names the call that asked for it.
func (w *Writer) askEncryption(cfg models.EncryptConfig, by string) {
	w.encryptCfg = &cfg
	w.encryptBy = by
	w.forceRewrite = true
}

// RemoveEncryption writes the output document without encryption, where an
// edit would otherwise keep the source's (see [Writer.WriteTo]). It forces a
// full rewrite. [Writer.Encrypt] or [WithEncryption], given before or after
// RemoveEncryption, overrides it. On an unencrypted document it is a full
// rewrite and nothing more.
//
// An encrypted Reader must have been opened with the correct password:
// otherwise [Writer.WriteTo] returns [ErrEncryptedNotAuthenticated] and writes
// nothing.
func (w *Writer) RemoveEncryption() {
	if w.refuseAfterRemediation("RemoveEncryption") != nil {
		return
	}
	w.decrypt = true
	w.forceRewrite = true
}

// SetFormField sets the value of an AcroForm field by its fully qualified name.
// Uses incremental update. The mutation is queued and applied when
// [Writer.WriteTo] is called, which returns [ErrFormFieldNotFound] and writes
// nothing when no field has the name.
//
// Each widget of a text field or a combo box is given an appearance that
// shows the new value on one line, in the font and colour its /DA names (ISO
// 32000-1, 12.7.3.3), so a viewer and [Writer.FlattenForm] show the new value
// rather than the one the stored appearance drew. A value outside
// WinAnsiEncoding is drawn with a program the fonts of [WithFieldFonts]
// offer; one no font draws leaves the widgets with no appearance (see
// [WithFieldFonts]). /NeedAppearances is set on the AcroForm, so a viewer
// that honours it lays the value out itself: aligned, wrapped or combed as
// the field asks. A password field and a list box keep their appearances.
//
// A check box or a radio button group takes value as the name of a state, one
// [models.FormField.States] lists or "Off", and each of its widgets shows that
// state where it has it and Off elsewhere. Any other field takes value as a
// text string. [Writer.WriteTo] returns [ErrFormFieldValue] and writes nothing
// for a value the field cannot hold:
//
//   - any value for a push button or a signature field;
//   - a state no widget of a check box or radio button group shows;
//   - a value none of the options of a list box or a combo box holds, unless
//     the combo box is editable.
//
// A button whose widgets state no appearance, and a choice field with no
// options, take any value. Use [Writer.SetFormFieldValues] to select several
// items of a list box.
func (w *Writer) SetFormField(name, value string, opts ...FormFieldOption) {
	if w.refuseAfterRemediation("SetFormField") != nil {
		return
	}
	fieldOpts := formFieldOptions(opts)
	w.queue("SetFormField", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			return mutations.SetFormField(ctx, alloc, doc, name, value, fieldOpts)
		},
	})
}

// SetFormFieldValues selects values in the list box with the fully qualified
// name name, as [Writer.SetFormField] sets a field: the selections, in the
// order given, as the field's value, and their positions among its options
// (ISO 32000-1, Table 231). The mutation is queued and applied when
// [Writer.WriteTo] is called.
//
// The field must allow several selections ([models.FormField.MultiSelect]),
// unless values holds one value, which any field takes as SetFormField takes
// it, and draws a combo box's widgets as SetFormField does. [Writer.WriteTo]
// returns [ErrFormFieldNotFound] when no field has the name, and [ErrFormFieldValue] for an empty values, for several values on a
// field that allows one, and for a value none of the field's options holds.
// Nothing is written then. values is copied.
func (w *Writer) SetFormFieldValues(name string, values []string, opts ...FormFieldOption) {
	if w.refuseAfterRemediation("SetFormFieldValues") != nil {
		return
	}
	values = slices.Clone(values)
	fieldOpts := formFieldOptions(opts)
	w.queue("SetFormFieldValues", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			return mutations.SetFormFieldValues(ctx, alloc, doc, name, values, fieldOpts)
		},
	})
}

// formFieldOptions applies opts to the options of a form field edit.
func formFieldOptions(opts []FormFieldOption) mutations.FieldOptions {
	var cfg formFieldOpts
	for _, o := range opts {
		o(&cfg)
	}
	return mutations.FieldOptions{Fonts: cfg.fonts.source}
}

// FlattenForm bakes form field appearances into page content streams and
// removes the AcroForm dictionary. Forces a full rewrite. The mutation is
// queued and applied when [Writer.WriteTo] is called.
//
// A widget with nothing to draw, no appearance and no value, goes with the
// form. So does a widget the viewer never displays, one whose Hidden or NoView
// flag is set (ISO 32000-1, Table 165), without being drawn: a NoView widget
// that prints loses its printed appearance, because content that shows only in
// print needs optional content usage that ISO 19005-1 to ISO 19005-3 and both
// parts of ISO 14289 forbid.
//
// A widget the viewer displays is drawn as it shows on screen, whether or not
// its Print flag is set, so it prints once flattened. Content that shows on
// screen and not in print needs the same optional content usage (ISO 32000-1,
// 8.11.4.4) those parts forbid: ISO 19005-1, 6.1.13 forbids optional content,
// and ISO 19005-2 and ISO 19005-3, 6.9, ISO 14289-1, 7.10 and ISO 14289-2, 8.7
// forbid the /AS array that applies it. The flattened page matches what the
// viewer displayed.
//
// On a tagged document each baked appearance is tagged under the structure
// element that enclosed its widget, a Form element taking the PrintField role
// of its field (ISO 32000-1, Table 348), or marked as an artifact when no
// element did, so the page content stays tagged or artifact as ISO 14289-1,
// 7.1 requires. A document with no structure tree keeps each one as plain
// page content, which default [Reader.ExtractText] returns, unless its XMP
// metadata claims PDF/UA (pdfuaid:part) or WTPDF: ISO 14289-1, 7.1 and ISO
// 14289-2, 8.2.2 then require the content to be tagged or an artifact, and
// each one is marked as an artifact (ISO 32000-1, 14.8.2.2), which
// [WithArtifacts] extracts.
//
// A widget that stores no appearance, or a placeholder the form asks the
// viewer to regenerate, is drawn from the value the field holds and the
// colours its /MK states (ISO 32000-1, 12.7.3.3 and 12.5.6.19), as a viewer
// draws it: a text or choice field's value on one line, in the font its /DA
// names, a checked button's tick. A value outside WinAnsiEncoding is drawn
// with a program the fonts of [WithFlattenFonts] offer. A text or choice
// value no font draws keeps the appearance the widget stores when that
// appearance already draws the value: the text it shows, its forms' included,
// is the value once white space is left out. Any other value no font draws
// fails [Writer.WriteTo] with [ErrFlattenIncomplete], naming the field, and
// writes nothing: a flatten that kept the field would promise a document
// without a form and hand over one whose widget outlives it.
func (w *Writer) FlattenForm(opts ...FlattenFormOption) {
	if w.refuseAfterRemediation("FlattenForm") != nil {
		return
	}
	var cfg flattenFormOpts
	for _, o := range opts {
		o(&cfg)
	}
	w.forceRewrite = true
	w.queue("FlattenForm", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			return mutations.FlattenFormWith(ctx, alloc, doc, mutations.FlattenOptions{Fonts: cfg.fonts.source})
		},
	})
}

// StampText overlays text (a watermark or stamp) on the specified
// 1-based pages, which name the Reader's pages (see [Writer]). If no pages are
// specified, the stamp is applied to every page the Writer holds when the
// stamp is queued: pages inserted on it before are stamped, pages deleted on
// it before are not. A diagonal, semi-transparent watermark is a [TextStamp]
// with a Rotation and an Opacity below 1. Uses incremental update. The
// mutation is queued and applied when [Writer.WriteTo] is called, which
// returns [ErrInvalidPageNumber] and writes nothing when a page named lies
// outside the Reader's pages.
//
// The stamp is marked as an /Artifact, which ISO 32000-1, 14.8.2.2 names a
// watermark to be and which keeps a tagged document conformant with
// ISO 14289-1, 7.1. One consequence is visible to callers:
// [Reader.ExtractText] omits the stamped text unless [WithArtifacts] is
// passed, the same way it treats any other artifact.
//
// The default font is a standard font and is NOT embedded, which
// ISO 14289-1, 7.21.4.1 requires of every font used for rendering. A stamp
// that has to survive PDF/UA validation needs a TTF supplied through
// [TextStamp.Font]: litho embeds the whole font program with a matching
// ToUnicode CMap. With the default font, PDF/UA validation reports a
// 7.21.4.1 violation naming the stamp font.
//
// A standard font draws only the characters of WinAnsiEncoding (ISO 32000-1,
// Annex D.2), Latin-1 and a few more. Text with any other character, Cyrillic
// or Japanese for instance, returns [ErrTextNotEncodable] at once and queues
// nothing; supply a TTF that covers it through [TextStamp.Font].
func (w *Writer) StampText(stamp TextStamp, pages ...int) error {
	if err := w.refuseAfterRemediation("StampText"); err != nil {
		return err
	}
	if stamp.Text == "" {
		return ErrEmptyText
	}
	if err := checkStampPosition(stamp.Position); err != nil {
		return err
	}
	if len(stamp.Font.ttf) == 0 && stamp.Fonts.source == nil {
		if err := mutations.CheckStandardFontText(stamp.Text); err != nil {
			return err
		}
	}
	w.queue("StampText", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			return mutations.StampText(ctx, alloc, doc, resolvedPages, textStampToOptions(stamp), pages)
		},
	})
	return nil
}

// StampImage overlays a JPEG or PNG image on the specified 1-based pages,
// which name the Reader's pages. If no pages are specified, the stamp is
// applied to every page the Writer holds when it is queued, as
// [Writer.StampText] describes. Uses incremental update. The mutation is
// queued and applied when [Writer.WriteTo] is called, which refuses a page out
// of range as [Writer.StampText] does.
//
// The stamp is marked as an /Artifact, so it does not cost a tagged document
// its ISO 14289-1, 7.1 conformance.
//
// Data that does not read as an image of the MimeType returns
// [ErrInvalidImage] at once and queues nothing. Only the image's header is read
// then, so a PNG whose pixel data is damaged fails [Writer.WriteTo] with the
// same error.
func (w *Writer) StampImage(stamp ImageStamp, pages ...int) error {
	if err := w.refuseAfterRemediation("StampImage"); err != nil {
		return err
	}
	if len(stamp.Data) == 0 {
		return ErrEmptyData
	}
	if err := checkStampPosition(stamp.Position); err != nil {
		return err
	}
	if stamp.MimeType != "image/jpeg" && stamp.MimeType != "image/png" {
		return fmt.Errorf("%w: %q", ErrUnsupportedMimeType, stamp.MimeType)
	}
	if err := mutations.CheckStampImage(stamp.Data, stamp.MimeType); err != nil {
		return err
	}
	w.queue("StampImage", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			return mutations.StampImage(ctx, alloc, doc, resolvedPages, mutations.ImageStampOptions{
				Data:     stamp.Data,
				MimeType: stamp.MimeType,
				X:        stamp.X,
				Y:        stamp.Y,
				Width:    stamp.Width,
				Height:   stamp.Height,
				Opacity:  stamp.Opacity,
				Rotation: stamp.Rotation,
				Position: stamp.Position,
			}, pages)
		},
	})
	return nil
}

// StampPDF overlays a page from another PDF document on the specified
// 1-based pages, which name the Reader's pages. If no pages are specified, the
// stamp is applied to every page the Writer holds when it is queued, as
// [Writer.StampText] describes. Uses incremental update. The mutation is
// queued and applied when [Writer.WriteTo] is called, which refuses a page out
// of range as [Writer.StampText] does, and a [PDFStamp.Page] outside the
// source's pages the same way.
//
// The stamp draws the source page as a viewer shows it: clipped to its crop
// box (ISO 32000-1, 14.11.2), the media box when it has none, and turned by its
// /Rotate (ISO 32000-1, 7.7.3.3, Table 30). Before [PDFStamp.Scale] and
// [PDFStamp.Rotation] apply, it spans the Width and Height [Reader.Page]
// reports for that page, and its bottom-left corner sits at [PDFStamp.X],
// [PDFStamp.Y], whichever point the source's box starts at. The source page's
// /UserUnit is not applied: the stamp is drawn at one point per unit, where
// [Reader.Page] multiplies the size by it.
//
// The stamp is marked as an /Artifact, so it does not cost a tagged document
// its ISO 14289-1, 7.1 conformance, and any text it carries is omitted from
// [Reader.ExtractText] unless [WithArtifacts] is passed.
//
// The source page becomes one form XObject whose content is the page's,
// decoded, and none of its operators is parsed. Its content may take
// [github.com/gotenberg/litho/pkg/models.Limits.MaxStreamBytes] of the
// source's limits; past a quarter of it, the content is read from the source
// while [Writer.WriteTo] writes the output rather than held until then, and
// past the whole of it [Writer.WriteTo] fails with
// [ErrPageContentTooLarge].
//
// A source that is encrypted makes [Writer.WriteTo] fail with
// [ErrEncryptionDropped] unless the caller says what the output carries: a
// new encryption ([Writer.Encrypt], [WithEncryption]) or none
// ([Writer.RemoveEncryption], [WithEncryptionRemoval]). The output keeps the
// encryption of the Writer's document at most, never the source's.
func (w *Writer) StampPDF(stamp PDFStamp, pages ...int) error {
	if err := w.refuseAfterRemediation("StampPDF"); err != nil {
		return err
	}
	if stamp.Source == nil {
		return ErrNilSource
	}
	if err := checkStampPosition(stamp.Position); err != nil {
		return err
	}
	w.takesFrom("StampPDF", stamp.Source)
	w.queue("StampPDF", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			srcPages, err := stamp.Source.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving stamp source pages: %w", err)
			}
			return mutations.StampPDF(ctx, alloc, doc, resolvedPages, mutations.PDFStampOptions{
				SourceDoc:   stamp.Source.doc,
				SourcePages: srcPages,
				Page:        stamp.Page,
				X:           stamp.X,
				Y:           stamp.Y,
				Scale:       stamp.Scale,
				Opacity:     stamp.Opacity,
				Rotation:    stamp.Rotation,
				Position:    stamp.Position,
			}, pages)
		},
	})
	return nil
}

// textStampToOptions translates a public [TextStamp] into the internal
// [mutations.TextStampOptions] the stamp engine consumes.
func textStampToOptions(s TextStamp) mutations.TextStampOptions {
	opts := mutations.TextStampOptions{
		Text:     s.Text,
		X:        s.X,
		Y:        s.Y,
		FontSize: s.FontSize,
		Opacity:  s.Opacity,
		Color:    s.Color,
		Rotation: s.Rotation,
		Position: s.Position,
	}
	if len(s.Font.ttf) > 0 {
		opts.TTFBytes = s.Font.ttf
	} else {
		name := s.Font.name
		if name == "" {
			name = "Helvetica"
		}
		opts.StandardFont = ast.PdfName(name)
		opts.Fonts = s.Fonts.source
	}
	return opts
}

// AddMissingLinks adds to each page the internal links the page of the same
// position in layout has and the page lacks. layout is the same document laid
// out the same way, page for page, such as the whole-document export of a
// document [Merge] joined from parts: the links that pointed from one part to
// another are the ones each part lost. Uses incremental update. The mutation
// is queued and applied when [Writer.WriteTo] is called, which fails with
// [ErrPageCountMismatch] when layout has another page count than the Writer
// holds then.
//
// An internal link is a Link annotation whose destination names a page of
// layout (ISO 32000-1, 12.5.6.5). The added link covers the same rectangle
// and points at the page of the same position as its target, at the same
// place. A page already holds a link when one of its links covers the same
// rectangle. Links to a URI, to another file or to a named destination layout
// does not define are not added.
//
// A tagged document gets a link only where one of its Link structure elements
// (ISO 32000-1, 14.8.4.4.2) holds no annotation and marks the same content as
// the layout link's element: the same page and the same marked-content
// identifiers. The link joins that element, so the output keeps its
// ISO 14289-1, 7.18.5 conformance, and its page tabs in structure order
// (7.18.3). A layout link with no such element is skipped: a tagged document
// never gets an untagged link.
//
// It returns a [models.MissingLinksReport] the Writer fills when it applies
// the edit. layout must stay open until [Writer.WriteTo] returns. A nil layout
// returns [ErrNilSource] at once and queues nothing.
func (w *Writer) AddMissingLinks(layout *Reader) (*models.MissingLinksReport, error) {
	if err := w.refuseAfterRemediation("AddMissingLinks"); err != nil {
		return nil, err
	}
	if layout == nil {
		return nil, ErrNilSource
	}
	report := &models.MissingLinksReport{}
	w.queue("AddMissingLinks", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			// A redaction and a remediation apply the queued edits before
			// WriteTo does, and one that fails leaves them queued, so the edit
			// can run more than once: each run starts from an empty report.
			*report = models.MissingLinksReport{}
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			layoutPages, err := layout.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving layout pages: %w", err)
			}
			result, err := mutations.AddMissingLinks(ctx, alloc, doc, resolvedPages, layout.doc, layoutPages)
			if err != nil {
				return err
			}
			*report = models.MissingLinksReport{Applied: true, Added: result.Added, Skipped: result.Skipped}
			return nil
		},
	})
	return report, nil
}

// SeparatePageResources gives each page that shares its /Resources dictionary
// with other pages a dictionary of its own, holding only the fonts, images and
// other resources the page uses (ISO 32000-1, 7.8.3). LibreOffice writes one
// dictionary for all pages, and a viewer that loads what a page's dictionary
// names before it draws the page, as PDF.js does, then reads every image of
// the document to show the first page. What the pages draw does not change.
// Uses incremental update. The mutation is queued and applied when
// [Writer.WriteTo] is called.
//
// It reads the content of each page that shares a dictionary, and adds a few
// hundred bytes for each page it changes.
//
// A page keeps the dictionary it shares when it uses all of it, when its
// content does not decode, or when a form, a pattern, a Type 3 font or an
// annotation it shows states no resources and takes them from the page. A
// document whose pages share nothing is left as it is.
func (w *Writer) SeparatePageResources() {
	if w.refuseAfterRemediation("SeparatePageResources") != nil {
		return
	}
	w.queue("SeparatePageResources", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			resolvedPages, err := w.reader.resolvePages(ctx)
			if err != nil {
				return fmt.Errorf("resolving pages: %w", err)
			}
			separated, err := mutations.SeparatePageResources(ctx, alloc, doc, resolvedPages)
			if err != nil {
				return err
			}
			doc.Logger.DebugContext(ctx, "page resources separated", slog.Int("pages", separated))
			return nil
		},
	})
}

// AddAttachment embeds a file in the document's /EmbeddedFiles name
// tree. This is the generic attachment API suitable for most use
// cases. The mutation is queued and applied when [Writer.WriteTo] is
// called.
//
// For PDF/A-3, Factur-X, or ZUGFeRD compliance where an embedded file
// must carry a /AFRelationship and appear in the catalog /AF array,
// use [Writer.AddAssociatedFile] instead.
//
// data is retained, not copied: the attachment is written when
// [Writer.WriteTo] drains the queue, so the caller must leave the slice
// untouched until then. Reusing the buffer in between puts the later
// contents in the file.
//
// An attachment of the same name replaces the earlier one. An empty mimeType
// writes the file with no /Subtype.
// [Writer.WriteTo] reports [ErrAttachmentTreeIncomplete] when the existing
// /EmbeddedFiles tree nests deeper than the attachment walk reads: the tree is
// rebuilt from that walk, so adding one attachment would drop the others.
// Nothing is written in that case.
func (w *Writer) AddAttachment(name string, data []byte, mimeType string) {
	if w.refuseAfterRemediation("AddAttachment") != nil {
		return
	}
	w.queue("AddAttachment", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			if err := mutations.AddAttachment(ctx, alloc, doc, name, data, mimeType); err != nil {
				// Translate at the boundary so a caller can match with
				// errors.Is without importing pkg/internal.
				if errors.Is(err, mutations.ErrAttachmentTreeIncomplete) {
					return fmt.Errorf("%w: %w", ErrAttachmentTreeIncomplete, err)
				}
				return err
			}
			return nil
		},
	})
}

// AddAssociatedFile embeds a file as a PDF/A-3+ associated file: sets
// /Subtype and /AFRelationship on the embedded-file stream and adds the
// filespec to the catalog /AF array. Use this for Factur-X and
// ZUGFeRD compliance.
//
// For generic attachments with no compliance requirement, prefer
// [Writer.AddAttachment].
//
// A file of the same name replaces the earlier one and takes its place in the
// /AF array. An empty MimeType writes no /Subtype, and an empty Relationship
// writes no /AFRelationship.
// [Writer.WriteTo] reports [ErrAttachmentTreeIncomplete] on a tree too deep to
// read, for the reason given on [Writer.AddAttachment].
func (w *Writer) AddAssociatedFile(af models.AssociatedFile) {
	if w.refuseAfterRemediation("AddAssociatedFile") != nil {
		return
	}
	w.queue("AddAssociatedFile", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			err := mutations.AddAttachmentWithOptions(ctx, alloc, doc, af.Name, af.Data, mutations.AttachmentOptions{
				MimeType:       af.MimeType,
				AFRelationship: af.Relationship,
				AddToCatalogAF: true,
			})
			if err != nil {
				if errors.Is(err, mutations.ErrAttachmentTreeIncomplete) {
					return fmt.Errorf("%w: %w", ErrAttachmentTreeIncomplete, err)
				}
				return err
			}
			return nil
		},
	})
}

// RemoveAttachment removes a file from the document's /EmbeddedFiles name
// tree by its filename. Uses incremental update. The mutation is queued and
// applied when [Writer.WriteTo] is called. It also drops the FileAttachment
// annotations that carry a file of that name. A name no attachment holds
// leaves the document untouched and is not an error.
// [Writer.WriteTo] reports [ErrAttachmentTreeIncomplete] when the tree nests
// deeper than the attachment walk reads. That truncation has two silent
// outcomes, which is why it refuses rather than proceeding: the rebuilt tree
// loses every entry past the bound, and a target sitting past it matches
// nothing, so the removal would report success having removed nothing.
func (w *Writer) RemoveAttachment(name string) {
	if w.refuseAfterRemediation("RemoveAttachment") != nil {
		return
	}
	w.queue("RemoveAttachment", mutation{
		apply: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
			if err := mutations.RemoveAttachment(ctx, alloc, doc, name); err != nil {
				if errors.Is(err, mutations.ErrAttachmentTreeIncomplete) {
					return fmt.Errorf("%w: %w", ErrAttachmentTreeIncomplete, err)
				}
				return err
			}
			return nil
		},
	})
}

// Sign applies a digital signature using the given signer. Signing always uses
// incremental update (required for ByteRange integrity).
//
// When the output is a full rewrite, [Writer.WriteTo] writes that rewrite
// first and signs it in an incremental update on top, as a caller would by
// writing, reopening and signing. Four cases take that path:
//
//   - [WithFullRewrite] is signed on top of the rewrite it asks for.
//   - An edit that forces a full rewrite ([Writer.DeletePages],
//     [Writer.InsertPages], [Writer.FlattenForm], [Writer.ClearMetadata],
//     [Writer.Redact]) is signed on top of the rewritten document.
//   - A remediation whose repairs need a full rewrite is signed on top of its
//     output, so the signed file validates like the unsigned one.
//   - A source litho repaired on reading, its cross-reference table rebuilt or
//     bytes found before its header, is rewritten as an unsigned write with an
//     edit rewrites it. An update appended to the damaged bytes would carry
//     their wrong offsets into the signed file.
//
// Sign registers the signer rather than queueing a mutation, so it may be
// called at any point, after a remediation included. It is the one call
// besides [Writer.WriteTo] and [Writer.Close] that a remediated Writer
// accepts (see [Writer]). [Writer.WriteTo] applies every queued mutation and
// every repair a remediation kept before computing the digest, and the
// signature covers the result either way. The signer runs once, in WriteTo.
// The files a remediation writes to revalidate its output are never signed.
//
// An encrypted source is signed under its own encryption. The update is
// encrypted under the source's key, its trailer repeats the source's /Encrypt
// and first /ID string (ISO 32000-1, 7.5.6), and the strings of the signature
// dictionary are encrypted like every other string but its /Contents, which
// stays in the clear (ISO 32000-2, 7.6.2). The ByteRange digest is over the
// encrypted bytes (ISO 32000-1, 12.8.1). The output opens with the source's
// passwords, and a signature the source already carries still verifies.
//
// The source decides. A remediation of an encrypted source works on a
// decrypted copy, and a [Pipeline] stage after a Split of an encrypted
// document works on one too: the signature goes on the output rewritten under
// the source's encryption, never on that copy. Signing is not compatible with
// a new encryption or a decryption of the output ([Writer.Encrypt],
// [WithEncryption], [Writer.RemoveEncryption], [WithEncryptionRemoval], a
// PDF/A remediation of an encrypted source, a [Pipeline] Merge of one), which
// [Writer.WriteTo] rejects with [ErrSignFullRewriteIncompatible]. To sign a
// decrypted document, write it, reopen the output and sign that.
//
// opts set the optional entries of the signature dictionary, the signing time
// and the field the signature goes in (see [SignOption]). A later call
// replaces the signer and the options of an earlier one.
func (w *Writer) Sign(signer plugins.Signer, opts ...SignOption) {
	w.signer = signer
	w.signLabel = w.editLabel
	w.signOpts = signOpts{}
	for _, o := range opts {
		o(&w.signOpts)
	}
}

// remediateConfig applies the remediation options and returns the
// resolved settings plus the internal options the RemediatePDFA and
// RemediatePDFUA entry points share. The font providers log what they skip
// to the Writer's logger, and the default page size [NewWriter] was given (see
// [WithDefaultPageSize]) sizes a page the remediation gives a media box.
func (w *Writer) remediateConfig(opts []RemediateOption) (remediateOpts, remediation.Options) {
	cfg := remediateOpts{preserveContent: true, tolerance: models.DefaultRegressionTolerance}
	for _, o := range opts {
		o(&cfg)
	}
	// The caller's provider comes first, so the system's fonts serve only
	// the fonts it supplies no program for.
	var providers []plugins.FontProvider
	if cfg.fonts != nil {
		providers = append(providers, cfg.fonts)
	}
	if cfg.systemFonts != nil {
		providers = append(providers, cfg.systemFonts)
	}
	remOpts := remediation.Options{
		Lang:            cfg.lang,
		PreserveContent: cfg.preserveContent,
		FigureAlt:       cfg.figureAlt,
		PinnedID:        cfg.documentID,
		Fonts:           fontProvider(w.logger(), providers),
		SystemFonts:     cfg.systemFonts != nil,
		WholeFonts:      cfg.wholeFonts,
	}
	if w != nil {
		remOpts.MediaBoxFallback = w.defaults.pageSize
	}
	return cfg, remOpts
}

// RemediatePDFA validates the document against the given PDF/A profile,
// applies targeted fixes, and queues the result for writing. The report
// describes what was fixed and what could not be fixed automatically.
//
// Its output is a full rewrite when the remediation changed the document,
// unless the document is signed: an incremental update would keep every
// object the remediation replaced or removed in the file. A signed document
// gets an incremental update, which keeps its signatures. A full rewrite would
// drop them (see [WithSignatureRemoval]).
//
// Its output is never encrypted, because every part of ISO 19005 forbids the
// Encrypt key in the trailer (6.1.3 in each). It returns
// [ErrPDFAForbidsEncryption] when [Writer.Encrypt] was called before it or
// [NewWriter] was given [WithEncryption]. [Writer.WriteTo] returns it for
// WithEncryption.
//
// At PDF/A-1a and PDF/A-1b its output carries no cross-reference stream, which
// ISO 19005-1, 6.1.4 forbids, and so no object stream, which requires one. It
// returns [ErrPDFA1ForbidsObjectStreams] when [NewWriter] was given
// [WithObjectStreams] or [WithXRefStream]. [Writer.WriteTo] returns it for
// either. [WithDedup] stays allowed.
//
// ISO 19005-1, 6.5.3 and ISO 19005-2 to ISO 19005-4, 6.3.2 require annotation
// flags that print an annotation and show it on screen. An annotation that
// shows neither on screen nor in print is removed rather than made visible.
// Such an annotation has its Hidden flag set, or its NoView flag set with
// neither Print nor ToggleNoView (ISO 32000-1, Table 165). A removal also
// takes:
//
//   - The annotation's pop-up and its replies.
//   - A widget's form field, when the widget was the field's only one.
//   - The structure element of a tagged document.
//
// [models.RemediationReport.Fixed] names each removal. A signed signature
// field keeps its widget. Every other annotation gets the flags those clauses
// require, so one that showed only in print now shows on screen too.
//
// At PDF/A-1a and PDF/A-1b, which forbid transparency (ISO 19005-1, 6.4), it
// flattens transparency first, in both modes, as [Writer.FlattenTransparency]
// does at its default resolution. Each page keeps its look, the transparent
// regions composited into opaque images and the text kept as text.
//
// A page past the render pixel budget is composited in bands, or at a lower
// resolution, as [models.Limits.MaxRenderPixels] says.
// [models.RemediationReport.Fixed] names a resolution below 300 dpi.
//
// A colour emoji, an image with a soft mask that a Type 3 glyph draws, stays
// text and takes an explicit mask of the same shape, finer than the image so
// that its edge stays smooth. One whose soft mask is no silhouette, a glass or
// a shadow, is composited over white where the rule below sets it opaque.
//
// What flattening leaves (annotation appearances, Type 3 glyphs that paint
// with transparency, a page it refuses) is set opaque only where litho's
// renderer draws every page it reaches, at 72 dpi, within 8 levels of the page
// left as it is, and otherwise keeps its /CA or /ca under 1, blend mode and
// soft masks, the violations of ISO 19005-1, 6.4 then in
// [models.RemediationReport.Residual]; given [WithAggressiveFixes] it is
// always set opaque. [models.RemediationReport.Fixed] says what was set
// opaque. A composite of images and shadings only is encoded as JPEG at
// quality 90 when that is smaller (see [WithFlattenJPEGQuality]). Every other
// composite is encoded losslessly.
//
// The integrity probe takes text flattening draws invisible, the text a
// constant alpha of 0 hid, as kept, and counts each composite as the images it
// replaced. An output it still refuses with its pages flattened is remediated
// again without flattening, its transparency then set opaque as above.
// [models.RemediationReport.RolledBack] lists the flattening.
//
// Given [WithPDFUA], it remediates to that PDF/UA profile too, and the output
// conforms to both profiles. A PDF/UA profile the PDF/A one does not pair
// with returns [ErrIncompatibleProfiles].
//
// It is the last edit on the Writer (see [Writer]). It judges the document the
// edits queued before it produce, and afterwards the Writer accepts
// [Writer.Sign], [Writer.WriteTo] and [Writer.Close] alone.
func (w *Writer) RemediatePDFA(ctx context.Context, profile models.PDFAProfile, opts ...RemediateOption) (_ *models.RemediationReport, err error) {
	defer recoverToError(w.logger(), "Writer.RemediatePDFA", &err)
	cfg, remOpts := w.remediateConfig(opts)
	revalidate := func(ctx context.Context, r *Reader) ([]error, error) {
		return r.ValidatePDFA(ctx, profile)
	}
	target := remediationTarget{method: "RemediatePDFA", pdfaClause: pdfaEncryptionClause(profile), xrefStreamClause: pdfaXRefStreamClause(profile)}
	run := func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
		return remediation.RemediatePDFA(ctx, doc, alloc, profile, remOpts.WithDisabled(disabled))
	}
	// Part 1 alone forbids transparency, and flattens it.
	bakes := compliance.PDFAPart(string(profile)) == 1
	if cfg.pdfua == "" {
		return w.remediateFlattening(ctx, target, cfg.tolerance, revalidate, run, bakes)
	}
	if err := checkPair(profile, cfg.pdfua); err != nil {
		return nil, err
	}
	pair := newPairedRemediation(cfg.pdfua, remOpts, revalidate, run)
	return w.remediateFlattening(ctx, pair.target(target), cfg.tolerance, pair.revalidate, pair.run, bakes)
}

// remediateFlattening runs [Writer.remediate] for a remediation whose engine,
// run, may flatten transparency ([remediation.FlattenFixer]), and remediates
// again with the flattening disabled when the output it flattened regresses.
// The flattening runs before every other fixer, outside the content tier a
// rollback discards, so no rollback reaches it, and the transparency is then
// set opaque as [Writer.RemediatePDFA] says. The probe accounts for what
// flattening changes by design (see [Writer.remediate]), so a regression here
// is a loss it does not account for. [models.RemediationReport.RolledBack]
// lists the abandoned flattening.
//
// With bakes, the paint under a constant alpha of 0 is left out first
// ([Writer.dropInvisiblePaint]), then the annotations painting with
// transparency are drawn into their pages ([Writer.bakeTransparentAnnotations]),
// so the flattening composites them with the page. The run without
// flattening starts from the document as it was before the drawing, the
// invisible paint left out.
func (w *Writer) remediateFlattening(ctx context.Context, target remediationTarget, tol models.RegressionTolerance, revalidate func(context.Context, *Reader) ([]error, error), run remediationRun, bakes bool) (*models.RemediationReport, error) {
	ctx, release, err := w.hold(ctx, rewriteCost)
	if err != nil {
		return nil, err
	}
	defer release()
	undoDrop, undoBake := func() {}, func() {}
	var dropLines, bakedLines []string
	if bakes {
		var err error
		undoDrop, dropLines, err = w.dropInvisiblePaint(ctx, target.method)
		if err != nil {
			return nil, err
		}
		undoBake, bakedLines, err = w.bakeTransparentAnnotations(ctx, target.method)
		if err != nil {
			undoDrop()
			return nil, err
		}
	}
	var flattened []string
	recording := func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
		rep, err := run(ctx, alloc, doc, disabled)
		if rep != nil && len(rep.Flattened) > 0 {
			flattened = append(flattened, rep.Flattened...)
		}
		return rep, err
	}
	report, err := w.remediate(ctx, target, tol, revalidate, recording)
	if err == nil {
		report.Fixed = slices.Concat(dropLines, bakedLines, report.Fixed)
		return report, nil
	}
	undoBake()
	if !errors.Is(err, ErrRemediationBrokePDF) || len(flattened) == 0 {
		undoDrop()
		return report, err
	}
	w.logger().Debug("remediate: output regressed with flattened transparency, remediating without flattening", slog.Any("err", err))
	report, err = w.remediate(ctx, target, tol, revalidate, func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
		return run(ctx, alloc, doc, append(slices.Clone(disabled), remediation.FlattenFixer))
	})
	if err != nil {
		undoDrop()
		return nil, err
	}
	report.Fixed = slices.Concat(dropLines, report.Fixed)
	report.RolledBack = dedupeFixes(append(flattened, report.RolledBack...))
	return report, nil
}

// RemediatePDFUA validates the document against the given PDF/UA profile,
// applies targeted fixes, and queues the result for writing. The report
// describes what was fixed and what could not be fixed automatically; see
// [models.RemediationReport.Residual], which the output's own pdfuaid claim
// does not account for.
//
// It writes no title and no language that neither the document nor the
// caller states, since only they can name a document and tell what it is
// written in. A document that states neither conforms only when the caller
// queues [Writer.SetMetadata] with a Title before the remediation and
// passes [WithLanguage]; without them the remediation lists ISO 14289-1,
// 7.1 and 7.2 (ISO 14289-2, 8.11.1 and 8.4.4) in Residual, and the output
// does not conform. Its first heading and its outline name no document.
//
// On a page whose author tagged part of the content, the text left out of the
// structure is tagged as paragraphs, placed by their position on the page,
// and only running headers, footers and page numbers that repeat across the
// pages, decoration and untagged images are marked as artifacts (ISO 14289-1,
// 7.1). Text it cannot tag faithfully, on pages that share one content stream
// or in glyphs that map to no character, stays untagged and its finding stays
// in Residual. A repair that leaves a reader of the structure less text than
// the source gave, past [models.RegressionTolerance.MaxTextDropRatio], is a
// regression.
//
// Its output is a full rewrite or an incremental update as
// [Writer.RemediatePDFA] describes.
//
// Its output may be encrypted, but a PDF/UA-1 output only with permissions
// that set bit 10 of the P key, which ISO 14289-1, 7.16 requires of an
// encrypted conforming file, and [models.EncryptConfig.Permissions] of -1 or
// from [models.Permissions.Mask] set it. ISO 32000-1, Table 22 makes the bit
// the permission to extract text and graphics in support of accessibility. The
// remediation judges its output before it is encrypted, so rather than report
// a document the write would then break, it returns
// [ErrPDFUAForbidsBarringAccessibility] when [Writer.Encrypt], or the
// [WithEncryption] given to [NewWriter], cleared the bit before it, and
// [Writer.WriteTo] returns it for WithEncryption.
//
// It is the last edit on the Writer (see [Writer]): it judges the document the
// edits queued before it produce, and afterwards the Writer accepts
// [Writer.Sign], [Writer.WriteTo] and [Writer.Close] alone.
func (w *Writer) RemediatePDFUA(ctx context.Context, profile models.PDFUAProfile, opts ...RemediateOption) (_ *models.RemediationReport, err error) {
	defer recoverToError(w.logger(), "Writer.RemediatePDFUA", &err)
	cfg, remOpts := w.remediateConfig(opts)
	revalidate := func(ctx context.Context, r *Reader) ([]error, error) {
		return r.ValidatePDFUA(ctx, profile)
	}
	target := remediationTarget{method: "RemediatePDFUA", accessibilityClause: pdfuaAccessibilityClause(profile), structureText: true}
	return w.remediate(ctx, target, cfg.tolerance, revalidate, func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
		return remediation.RemediatePDFUA(ctx, doc, alloc, profile, remOpts.WithDisabled(disabled))
	})
}

// RemediateWTPDF applies the Well-Tagged PDF fixer set for the given
// conformance level and returns a report of what was fixed and what
// remains. WTPDF adopts the ISO 14289-2 requirements, so the fixes are the
// PDF/UA-2 ones, plus the PDF Declaration WTPDF states of its own.
//
// Its output is a full rewrite or an incremental update as
// [Writer.RemediatePDFA] describes.
//
// Violations the level does not state are never reported: the run is judged
// by [Reader.ValidateWTPDF], which applies the level's rule subtractions.
//
// It is the last edit on the Writer (see [Writer]): it judges the document the
// edits queued before it produce, and afterwards the Writer accepts
// [Writer.Sign], [Writer.WriteTo] and [Writer.Close] alone.
func (w *Writer) RemediateWTPDF(ctx context.Context, profile models.WTPDFProfile, opts ...RemediateOption) (_ *models.RemediationReport, err error) {
	defer recoverToError(w.logger(), "Writer.RemediateWTPDF", &err)
	cfg, remOpts := w.remediateConfig(opts)
	revalidate := func(ctx context.Context, r *Reader) ([]error, error) {
		return r.ValidateWTPDF(ctx, profile)
	}
	return w.remediate(ctx, remediationTarget{method: "RemediateWTPDF", structureText: true}, cfg.tolerance, revalidate, func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
		return remediation.RemediateWTPDF(ctx, doc, alloc, profile, remOpts.WithDisabled(disabled))
	})
}

// RemediateFacturX embeds the supplied invoice XML as a Factur-X
// associated file, remediates the document against the configured
// PDF/A-3 profile, and injects the four `fx:` XMP properties plus the
// PDF/A extension schema declaration the format requires.
//
// Its output is a full rewrite or an incremental update as
// [Writer.RemediatePDFA] describes.
//
// The returned [models.RemediationReport] aggregates the underlying PDF/A-3
// fixes plus the Factur-X-specific operations.
//
// There is no RemediateZUGFeRD: the ZUGFeRD 2.1+ generation is
// byte-for-byte Factur-X, so use this method with the defaults. The
// legacy generations differ only in the embedded file name and
// relationship, which [models.FacturXConfig] can reproduce:
//
//   - ZUGFeRD 2.1+ / Factur-X: the defaults, which follow the level.
//   - ZUGFeRD 2.0:             FileName "zugferd-invoice.xml", Relationship "Alternative".
//   - ZUGFeRD 1.0:             FileName "ZUGFeRD-invoice.xml", Relationship "Alternative".
//
// The legacy 1.0/2.0 generations also use an older XMP namespace and
// conformance vocabulary that this method does not emit, so the output
// is a PDF/A-3 carrying a legacy-named CII payload rather than a fully
// spec-valid legacy ZUGFeRD file. Producing genuine 1.0/2.0 output is
// out of scope.
//
// It is the last edit on the Writer (see [Writer]): it judges the document the
// edits queued before it produce, and afterwards the Writer accepts
// [Writer.Sign], [Writer.WriteTo] and [Writer.Close] alone.
//
// Its output is a PDF/A-3 file, never encrypted (ISO 19005-3, 6.1.3): it
// returns [ErrPDFAForbidsEncryption] when [Writer.Encrypt] was called before
// it or [NewWriter] was given [WithEncryption], and [Writer.WriteTo] returns
// it for WithEncryption.
//
// Given [WithPDFUA] with [models.PDFUA1], it remediates to PDF/UA-1 too, and
// the output is a Factur-X invoice that conforms to PDF/UA-1. PDF/UA-2
// returns [ErrIncompatibleProfiles].
//
// With the file name of the level, the default, the output is a Factur-X
// invoice and is judged as one: the residual holds what
// [Reader.ValidateFacturX] finds failing on it, the XSD and Schematron
// verdicts on the invoice XML included, and leaves out its warnings, as
// [models.FacturXReport.Fatals] does. An empty residual means the output
// validates. Before reading the document, it returns [ErrInvoiceNotCII] for an
// invoice XML that is not a Cross-Industry Invoice, and
// [ErrFacturXLevelMismatch] when the XML declares another level than
// [models.FacturXConfig.Level] (Factur-X 1.0.07, 4.3). An XRechnung invoice is
// accepted at BASIC, EN 16931 and EXTENDED, where it validates, and a PEPPOL
// BIS Billing invoice at EN 16931. Another file name, a legacy ZUGFeRD layout,
// is judged against the PDF/A-3 profile alone and its XML is not checked.
func (w *Writer) RemediateFacturX(ctx context.Context, cfg models.FacturXConfig, opts ...RemediateOption) (_ *models.RemediationReport, err error) {
	defer recoverToError(w.logger(), "Writer.RemediateFacturX", &err)
	if len(cfg.InvoiceXML) == 0 {
		return nil, ErrEmptyInvoiceXML
	}
	if !cfg.Level.IsValid() {
		return nil, fmt.Errorf("%w: %q", ErrInvalidFacturXLevel, cfg.Level)
	}
	profile := cfg.Profile
	if profile == "" {
		profile = models.DefaultFacturXProfile
	}
	if profile != models.PDFA3a && profile != models.PDFA3b && profile != models.PDFA3u {
		return nil, fmt.Errorf("%w: got %q", ErrInvalidFacturXProfile, profile)
	}
	embedding := compliance.FacturXEmbeddingFor(cfg.Level)
	fileName := cfg.FileName
	if fileName == "" {
		fileName = embedding.FileName
	}
	docType := cfg.DocumentType
	if docType == "" {
		docType = models.DefaultFacturXDocumentType
	}
	relationship := cfg.Relationship
	if relationship == "" {
		relationship = embedding.Relationship
	}

	// A file name of the level's own embeds a Factur-X invoice, which the
	// output is judged as: the invoice XML must declare the level asked for,
	// and the residual is what Reader.ValidateFacturX finds failing. Another
	// name embeds a legacy ZUGFeRD payload, judged as its PDF/A-3 base alone.
	facturX := fileName == embedding.FileName

	rcfg, remOpts := w.remediateConfig(opts)
	if rcfg.pdfua != "" {
		if err := checkPair(profile, rcfg.pdfua); err != nil {
			return nil, err
		}
	}
	if facturX {
		if err := checkInvoiceLevel(cfg.InvoiceXML, cfg.Level); err != nil {
			return nil, err
		}
	}
	revalidate := func(ctx context.Context, r *Reader) ([]error, error) {
		if facturX {
			return facturXResidual(ctx, r, profile)
		}
		return r.ValidatePDFA(ctx, profile)
	}
	fxOpts := models.FacturXConfig{
		InvoiceXML:   cfg.InvoiceXML,
		Level:        cfg.Level,
		Profile:      profile,
		FileName:     fileName,
		DocumentType: docType,
		Relationship: relationship,
	}
	target := remediationTarget{method: "RemediateFacturX", pdfaClause: pdfaEncryptionClause(profile)}
	run := func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
		return remediation.RemediateFacturX(ctx, doc, alloc, fxOpts, remOpts.WithDisabled(disabled))
	}
	if rcfg.pdfua == "" {
		return w.remediate(ctx, target, rcfg.tolerance, revalidate, run)
	}
	pair := newPairedRemediation(rcfg.pdfua, remOpts, revalidate, run)
	return w.remediate(ctx, pair.target(target), rcfg.tolerance, pair.revalidate, pair.run)
}

// RepairFacturX repairs the PDF-container metadata of a received hybrid
// invoice (Factur-X or ZUGFeRD): catalog /AF membership, the invoice filespec
// /AFRelationship and /F + /UF pair, and the embedded stream /Subtype. The
// invoice XML payload is business data and is never modified; XSD or
// Schematron findings inside it remain in the residual list. The residual
// holds what [Reader.ValidateFacturX] finds failing on the output and leaves
// out its warnings, as [models.FacturXReport.Fatals] does, so it matches
// [Writer.RemediateFacturX] on the same invoice. Returns
// [ErrNoInvoiceAttachment] when the document carries no known invoice
// attachment. Use [Writer.RemediateFacturX] to embed a new invoice instead.
//
// It is the last edit on the Writer (see [Writer]): it judges the document the
// edits queued before it produce, and afterwards the Writer accepts
// [Writer.Sign], [Writer.WriteTo] and [Writer.Close] alone.
//
// A repaired invoice is a PDF/A-3 file, never encrypted (ISO 19005-3, 6.1.3):
// it returns [ErrPDFAForbidsEncryption] when [Writer.Encrypt] was called before
// it or [NewWriter] was given [WithEncryption], and [Writer.WriteTo] returns
// it for WithEncryption.
//
// Given [WithPDFUA] with [models.PDFUA1], it remediates the document to
// PDF/UA-1 too, and judges the output against both. The repair still touches
// no invoice XML, while the PDF/UA remediation may tag the pages and repair
// what PDF/UA-1 requires. PDF/UA-2 returns [ErrIncompatibleProfiles], and a
// document without an invoice [ErrNoInvoiceAttachment], before either runs.
func (w *Writer) RepairFacturX(ctx context.Context, opts ...RemediateOption) (_ *models.RemediationReport, err error) {
	defer recoverToError(w.logger(), "Writer.RepairFacturX", &err)
	rcfg := remediateOpts{preserveContent: true, tolerance: models.DefaultRegressionTolerance}
	for _, o := range opts {
		o(&rcfg)
	}
	revalidate := func(ctx context.Context, r *Reader) ([]error, error) {
		return facturXResidual(ctx, r, models.PDFA3b)
	}
	// A Factur-X invoice is a PDF/A-3 file, so the repaired one is never
	// encrypted either.
	target := remediationTarget{method: "RepairFacturX", pdfaClause: pdfaEncryptionClause(models.PDFA3b)}
	// The repair runs no content-tier fixer, so there is none to disable.
	run := func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ []string) (*remediation.Report, error) {
		fixes, repairErr := remediation.RepairHybridInvoice(ctx, doc, alloc)
		if repairErr != nil {
			return nil, repairErr
		}
		if fixes == nil {
			// No known invoice attachment, so nothing to repair: the run
			// fails, which writes nothing and leaves the Writer as it was,
			// open to edits. A later round runs on an output the first round
			// found the attachment in.
			return nil, ErrNoInvoiceAttachment
		}
		return &remediation.Report{Fixed: fixes}, nil
	}
	if rcfg.pdfua == "" {
		return w.remediate(ctx, target, rcfg.tolerance, revalidate, run)
	}
	if err := checkPair(models.PDFA3b, rcfg.pdfua); err != nil {
		return nil, err
	}
	_, remOpts := w.remediateConfig(opts)
	pair := newPairedRemediation(rcfg.pdfua, remOpts, revalidate, run)
	// The PDF/UA engine runs first, and would remediate a document the repair
	// then refuses: the refusal comes before it.
	pair.first = func(ctx context.Context, doc *document.Document) error {
		found, err := remediation.HasHybridInvoice(ctx, doc)
		if err != nil {
			return err
		}
		if !found {
			return ErrNoInvoiceAttachment
		}
		return nil
	}
	return w.remediate(ctx, pair.target(target), rcfg.tolerance, pair.revalidate, pair.run)
}

// checkPageTree returns the [ErrMalformedPDF] error of a document whose page
// tree cannot be reached, and nil otherwise. It resolves the tree afresh: the
// Reader caches the tree it resolves, and the Writer numbers the pages a /Kids
// array holds directly (see [Writer.promotePageTree]) after this runs, so a
// tree cached here would miss them. A cancelled ctx is left to the write.
func checkPageTree(ctx context.Context, doc *document.Document) error {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err == nil {
		_, err = document.ResolvePages(ctx, doc, catalog)
	}
	if errors.Is(err, ErrMalformedPDF) {
		return err
	}
	return nil
}

// integritySnap captures the signals the post-remediation probe compares
// against the baseline measured on the source [Reader].
type integritySnap struct {
	pageCount int
	// textLen counts the characters of extractable text, see
	// [probeIntegrity].
	textLen int
	// pageText counts them page by page, textLen being their sum: the
	// probe weighs a drop on each page ([evaluateRegression]).
	pageText   []int
	imageCount int
	// invisible reports that textLen counts invisible text too
	// ([WithInvisibleText]), as a remediation that flattened transparency
	// measures it: see [Writer.remediate].
	invisible bool
	// tree reports that pageTree is read: the characters of each page
	// outside every artifact but a pagination one, see
	// [probeIntegrityText].
	tree     bool
	pageTree []int
}

// probeIntegrity samples the observable surface area of a document: its
// page count, the number of characters of extractable text on each page,
// and the total number of image references. Per-page extraction failures
// (missing fonts, OCR-only pages, decode errors) count as zero rather than
// aborting the probe. The baseline may suffer the same failures, and the
// comparison only needs relative movement between baseline and post. When
// tree is set it reads the text a reader of the structure is given as well
// (see [probeIntegrityText]).
//
// The text counted includes artifact text ([WithArtifacts]). An artifact is
// still drawn on the page (ISO 32000-1, 14.8.2.2), so marking text as one, as
// auto-tagging does a running header or a page number, loses nothing a viewer
// shows, and pdf.js extracts it. Counting it as lost failed the whole
// remediation of a document whose page furniture was most of its text.
//
// A code of a Type 0 font that no mapping gives a character, which ISO
// 32000-1, 9.10.2 gives no Unicode value, counts as one character, U+FFFD
// ([withUnvaluedMarked]), whatever the default extraction reads for it: its
// own value while litho cannot tell its CID, nothing once litho holds the
// font's whole encoding CMap and the code selects .notdef (9.7.6.3). A repair
// that inlines or embeds a CMap moves such a code from one reading to the
// other, shows the same glyph, and loses no character a reader is given. The
// code still counts, so a repair that removes its glyph loses text all the
// same. Characters are counted rather than bytes, so that a repair giving
// such a code its value, as a /ToUnicode CMap does, weighs one character
// against one.
//
// # Corpus evidence
//
//   - pdfjs basicapi.pdf, bug1749563.pdf, file_pdfjs_form.pdf, issue3214.pdf,
//     litho defaultcs_4.pdf, offlimits_1b.pdf, govdocs thread_400_400397.pdf:
//     the PDF/UA-1 and PDF/UA-2 remediations failed once auto-tagging marked
//     their page numbers and running heads as pagination artifacts, which took
//     13% to 100% of the text the default extraction keeps.
//   - litho/pdf cmapverabase_2b.pdf: K7 shows U+FA2E, which PDF.js's
//     UniKS-UTF16-H maps and veraPDF's leaves unmapped. Remediation embeds
//     veraPDF's copy at PDF/A-1a and 1b, after which the code selects
//     .notdef. Weighed as lost text in bytes, it rolled back all eight CMap
//     repairs at both levels.
func probeIntegrity(ctx context.Context, r *Reader, tree bool) (integritySnap, error) {
	return probeIntegrityText(ctx, r, false, tree)
}

// probeIntegrityText is [probeIntegrity], counting invisible text too when
// invisible is set, and, when tree is set, the text a reader of the structure
// is given as well: the characters of each page outside every artifact but a
// pagination one (/Type /Pagination, ISO 32000-1, 14.8.2.2.2), the running
// headers, footers and page numbers auto-tagging and the content-artifact fixer
// mark as such. Assistive technology reads the structure tree and skips
// artifacts (ISO 14289-1, 7.1), so text a remediation moves into a plain
// artifact is text a reader loses, though a viewer still draws it; text it
// moves into page furniture is what a reader of the structure skips on every
// page by design, and is kept in the count.
func probeIntegrityText(ctx context.Context, r *Reader, invisible, tree bool) (integritySnap, error) {
	snap := integritySnap{invisible: invisible, tree: tree}
	pages, err := r.PageCount(ctx)
	if err != nil {
		return snap, fmt.Errorf("page count: %w", err)
	}
	snap.pageCount = pages
	shared := r.sharedPageOperations(ctx)
	for p := 1; p <= pages; p++ {
		if err := ctx.Err(); err != nil {
			return snap, err
		}
		opts := []ExtractTextOption{WithArtifacts(), withUnvaluedMarked()}
		if invisible {
			opts = append(opts, WithInvisibleText())
		}
		text, extractErr := r.extractText(ctx, p, shared, opts...)
		n := 0
		if extractErr == nil {
			n = utf8.RuneCountInString(text)
		}
		snap.textLen += n
		snap.pageText = append(snap.pageText, n)
		if tree {
			treeOpts := []ExtractTextOption{withPaginationArtifacts(), withUnvaluedMarked()}
			if invisible {
				treeOpts = append(treeOpts, WithInvisibleText())
			}
			treeText, treeErr := r.extractText(ctx, p, shared, treeOpts...)
			n := 0
			if treeErr == nil {
				n = utf8.RuneCountInString(treeText)
			}
			snap.pageTree = append(snap.pageTree, n)
		}
		images, imagesErr := r.ExtractImages(ctx, p)
		if imagesErr == nil {
			snap.imageCount += len(images)
		}
	}
	return snap, nil
}

// maxSharedContents bounds the parsed contents [Reader.sharedPageOperations]
// holds at once. Anti-DoS guard, not spec-mandated: pages that share a
// content stream name it in a run or alternate between a few, and a content
// past the bound is parsed again for each page, as every content was before
// it was shared.
const maxSharedContents = 4

// sharedPageOperations returns the [pageOperations] of a pass over every
// page in order, which parses once a content several pages name: the same
// stream or array of streams through a reference, or a direct array of the
// same streams. A page's operations are a function of its /Contents alone
// (ISO 32000-1, 7.7.3.3), so the pages naming one read the same operations.
// The operations are held from the first page naming the content to the
// last, at most [maxSharedContents] contents at once; a page whose content
// no other page names is parsed as [Reader.ExtractText] parses it.
func (r *Reader) sharedPageOperations(ctx context.Context) pageOperations {
	pages, err := r.resolvePages(ctx)
	if err != nil {
		return nil
	}
	left := make(map[string]int)
	for _, pg := range pages {
		if key, ok := contentsKey(pg.Dict["Contents"]); ok {
			left[key]++
		}
	}
	held := make(map[string][]content.Operation)
	return func(ctx context.Context, page *document.Page) ([]content.Operation, error) {
		key, ok := contentsKey(page.Dict["Contents"])
		if !ok || left[key] < 2 && held[key] == nil {
			return r.parsePageOperations(ctx, page)
		}
		left[key]--
		ops, found := held[key]
		if !found {
			parsed, err := r.parsePageOperations(ctx, page)
			if err != nil || len(held) >= maxSharedContents {
				return parsed, err
			}
			ops = parsed
		}
		if left[key] == 0 {
			delete(held, key)
		} else {
			held[key] = ops
		}
		return ops, nil
	}
}

// contentsKey returns the key a page's /Contents is known by in
// [Reader.sharedPageOperations]: the object number of a stream or array
// named through a reference, or the object numbers of the streams of a
// direct array, in order. A direct array holding anything but references
// has no key.
func contentsKey(contentsObj ast.PdfObject) (string, bool) {
	switch v := contentsObj.(type) {
	case ast.PdfIndirectRef:
		return strconv.Itoa(v.ObjectNum), true
	case ast.PdfArray:
		var b strings.Builder
		b.WriteByte('[')
		for _, elem := range v {
			ref, ok := elem.(ast.PdfIndirectRef)
			if !ok {
				return "", false
			}
			b.WriteString(strconv.Itoa(ref.ObjectNum))
			b.WriteByte(' ')
		}
		return b.String(), true
	}
	return "", false
}

// remediationTarget names what a remediation run is for: method, the Writer
// method, which the refusal of a later call names, pdfaClause, the ISO 19005
// clause that forbids encrypting the output, "" when the profile is not a
// PDF/A one, and accessibilityClause, the ISO 14289 clause that requires an
// encrypted output to permit extraction for accessibility, "" when the profile
// states none, and xrefStreamClause, the ISO 19005 clause that forbids a
// cross-reference stream in the output, "" when the profile permits one.
type remediationTarget struct {
	method              string
	pdfaClause          string
	accessibilityClause string
	xrefStreamClause    string
	// rounds bounds the rounds of the run, the first included, 0 for
	// maxRemediationRounds.
	rounds int
	// begin, when set, runs before the first round of every run, so that an
	// engine keeping state across rounds starts each run afresh: a run
	// [Writer.remediateFlattening] repeats included.
	begin func()
	// engines counts the engines the rounds alternate between, 0 for one. A
	// run ends once each of them has run a round that repaired nothing on
	// the output standing.
	engines int
	// structureText makes the integrity probe weigh the text a reader of the
	// structure is given (see [probeIntegrityText]): set for the PDF/UA and
	// WTPDF targets, whose fixers tag content and mark artifacts.
	structureText bool
}

// engineCount returns the number of engines the rounds of t alternate
// between.
func (t remediationTarget) engineCount() int {
	return max(t.engines, 1)
}

// maxRounds returns the bound on the rounds of a run for t.
func (t remediationTarget) maxRounds() int {
	if t.rounds > 0 {
		return t.rounds
	}
	return maxRemediationRounds
}

// checkPair returns [ErrIncompatibleProfiles] when no file can conform to the
// PDF/A profile pdfa and the PDF/UA profile pdfua together: PDF/UA-1 requires a
// PDF version from 1.0 to 1.7 (ISO 14289-1, 6.1), PDF/UA-2 version 2.0 (ISO
// 14289-2, 6.1), and PDF/A-4 a 2.x version (ISO 19005-4, 6.1.2), while PDF/A-1
// to PDF/A-3 build on PDF 1.4 and ISO 32000-1. A profile neither part names
// is left to the validation, which refuses it as it refuses it alone.
func checkPair(pdfa models.PDFAProfile, pdfua models.PDFUAProfile) error {
	aPart, uaPart := compliance.PDFAPart(string(pdfa)), compliance.PDFUAPart(string(pdfua))
	if aPart == 0 || uaPart == 0 {
		return nil
	}
	if (aPart == 4) != (uaPart == 2) {
		return fmt.Errorf("%w: %s requires PDF/UA-%d, not %s", ErrIncompatibleProfiles, pdfa, pairedPDFUAPart(aPart), pdfua)
	}
	return nil
}

// pairedPDFUAPart returns the part of ISO 14289 that pairs with part aPart of
// ISO 19005 (see [checkPair]).
func pairedPDFUAPart(aPart int) int {
	if aPart == 4 {
		return 2
	}
	return 1
}

// maxPairRemediationRounds bounds the rounds of a remediation to a PDF/A and a
// PDF/UA profile together ([WithPDFUA]), counting the first. Anti-livelock
// guard, not spec-mandated: the two engines take turns, so four rounds give
// each a pass on what the other repaired, and a repair of one the other
// undoes must terminate instead of looping.
const maxPairRemediationRounds = 4

// pairEngine names the engine a round of a paired remediation runs.
type pairEngine int

const (
	// pairNone is the engine before the first round.
	pairNone pairEngine = iota
	// pairPDFUA is the PDF/UA engine.
	pairPDFUA
	// pairPDFA is the engine of the PDF/A-based target: PDF/A, Factur-X, or
	// the repair of a received invoice.
	pairPDFA
)

// pairedRemediation remediates to a PDF/A-based target and a PDF/UA profile
// together ([WithPDFUA]). Each round runs one engine on the output of the
// round before: the PDF/UA one first, then the other one's, as long as the
// other profile leaves violations, and the same one again otherwise. Every
// output is judged against both profiles. Its state belongs to one remediation
// on one goroutine.
type pairedRemediation struct {
	pdfua models.PDFUAProfile
	// validateA judges an output against the PDF/A-based target, and
	// validateUA against the PDF/UA profile.
	validateA, validateUA func(context.Context, *Reader) ([]error, error)
	// runA runs the engine of the PDF/A-based target, and runUA the PDF/UA
	// one.
	runA, runUA remediationRun
	// first, when set, runs before the first round, and its error fails the
	// remediation as the first round's would.
	first func(context.Context, *document.Document) error
	// last is the engine of the round that ran last.
	last pairEngine
	// leftA and leftUA count the violations of each profile in the output
	// judged last, which is the output the next round repairs. A round whose
	// output is not kept hands the next round to the other engine, and the
	// remediation ends when that one repairs nothing either.
	leftA, leftUA int
}

// begin starts a remediation run afresh (see [remediationTarget.begin]).
func (p *pairedRemediation) begin() {
	p.last, p.leftA, p.leftUA = pairNone, 0, 0
}

// revalidate judges the output r reads against both profiles, the PDF/A-based
// target's violations first.
func (p *pairedRemediation) revalidate(ctx context.Context, r *Reader) ([]error, error) {
	a, err := p.validateA(ctx, r)
	if err != nil {
		return nil, err
	}
	ua, err := p.validateUA(ctx, r)
	if err != nil {
		return nil, err
	}
	p.leftA, p.leftUA = len(a), len(ua)
	return append(slices.Clone(a), ua...), nil
}

// next returns the engine of the next round: the PDF/UA one first, then the
// other one while the other profile leaves violations, and the profile that
// still has some otherwise.
func (p *pairedRemediation) next() pairEngine {
	switch {
	case p.last == pairNone:
		return pairPDFUA
	case p.last == pairPDFUA && p.leftA > 0:
		return pairPDFA
	case p.last == pairPDFA && p.leftUA > 0:
		return pairPDFUA
	case p.leftA > 0:
		return pairPDFA
	default:
		return pairPDFUA
	}
}

// run runs one round, with the engine [pairedRemediation.next] picks.
func (p *pairedRemediation) run(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
	engine := p.next()
	if p.last == pairNone && p.first != nil {
		if err := p.first(ctx, doc); err != nil {
			return nil, err
		}
	}
	p.last = engine
	if engine == pairPDFUA {
		return p.runUA(ctx, alloc, doc, disabled)
	}
	return p.runA(ctx, alloc, doc, disabled)
}

// target returns t set to run the pair: its rounds, its fresh start, and the
// accessibility clause of the PDF/UA profile.
func (p *pairedRemediation) target(t remediationTarget) remediationTarget {
	t.accessibilityClause = pdfuaAccessibilityClause(p.pdfua)
	t.structureText = true
	t.rounds = maxPairRemediationRounds
	t.engines = 2
	t.begin = p.begin
	return t
}

// newPairedRemediation returns the paired remediation of the PDF/A-based
// target that validateA judges and runA repairs with the PDF/UA profile pdfua,
// whose engine runs with remOpts.
func newPairedRemediation(pdfua models.PDFUAProfile, remOpts remediation.Options, validateA func(context.Context, *Reader) ([]error, error), runA remediationRun) *pairedRemediation {
	return &pairedRemediation{
		pdfua:     pdfua,
		validateA: validateA,
		validateUA: func(ctx context.Context, r *Reader) ([]error, error) {
			return r.ValidatePDFUA(ctx, pdfua)
		},
		runA: runA,
		runUA: func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error) {
			return remediation.RemediatePDFUA(ctx, doc, alloc, pdfua, remOpts.WithDisabled(disabled))
		},
	}
}

// pdfaXRefStreamClause returns the clause of profile that forbids
// cross-reference streams, "" when the profile permits them. ISO 19005-1,
// 6.1.4 forbids them at PDF/A-1a and PDF/A-1b. ISO 19005-2, ISO 19005-3 and
// ISO 19005-4 are written against PDF 1.7 and PDF 2.0, which define them, and
// forbid neither them nor object streams.
func pdfaXRefStreamClause(profile models.PDFAProfile) string {
	if profile == models.PDFA1a || profile == models.PDFA1b {
		return "ISO 19005-1, 6.1.4"
	}
	return ""
}

// writesXRefStream reports whether the write cfg selects can carry a
// cross-reference stream: [WithXRefStream] asks for one, and packing
// ([WithObjectStreams]) requires one.
func (o writeOpts) writesXRefStream() bool {
	return o.xrefStream || o.packObjectStreams
}

// xrefStreamOption names the option of cfg that asks for a cross-reference
// stream, for a refusal to cite.
func (o writeOpts) xrefStreamOption() string {
	if o.packObjectStreams {
		return "WithObjectStreams"
	}
	return "WithXRefStream"
}

// pdfuaAccessibilityClause returns the clause of profile that requires an
// encrypted conforming file to set bit 10 of its P key, "" when it states
// none. ISO 14289-1, 7.16 does. The PDF/UA-2 profile holds no such rule. ISO
// 32000-2, Table 22 marks the bit "Not used", and an output declaring PDF 2.0
// sets it whatever the mask (see [models.EncryptConfig.Permissions]).
func pdfuaAccessibilityClause(profile models.PDFUAProfile) string {
	if profile == models.PDFUA1 {
		return "ISO 14289-1, 7.16"
	}
	return ""
}

// accessibilityPermission is bit 10 of the P key of a standard security
// handler, the permission to extract text and graphics in support of
// accessibility (ISO 32000-1, 7.6.3.2, Table 22).
const accessibilityPermission = crypto.AccessibilityPermission

// permitsAccessibility reports whether the permissions p of an encryption set
// [accessibilityPermission].
func permitsAccessibility(p int32) bool {
	return p&accessibilityPermission != 0
}

// pdfaEncryptionClause returns the clause of the ISO 19005 part of profile
// that forbids the Encrypt key in the trailer. Every part states it in 6.1.3:
// ISO 19005-1, 6.1.3, ISO 19005-2, 6.1.3, ISO 19005-3, 6.1.3 and ISO 19005-4,
// 6.1.3.
func pdfaEncryptionClause(profile models.PDFAProfile) string {
	part, _ := strings.CutPrefix(string(profile), "PDF/A-")
	if part == "" {
		return "ISO 19005, 6.1.3"
	}
	return "ISO 19005-" + part[:1] + ", 6.1.3"
}

// materialize writes the edits queued on the Writer to a temp file and makes
// that file the document the Writer edits (see [Writer.rebase]), so a
// remediation validates, repairs and measures the document the caller staged
// rather than the source. It does nothing when nothing is queued. method names
// the Writer method that reads the document, a remediation,
// [Writer.FlattenTransparency] or [Writer.Redact]'s raster fallback, and a
// failure names it.
//
// The remediation validated the source while its fixers repaired the objects
// the queued edits had staged, so it neither saw what an edit introduced nor
// knew what an edit had removed, and its report said so: the transparency a
// stamp drawn at half opacity puts on a page, which ISO 19005-2, 6.2.10
// judges, went unseen, and a page deletion left the report claiming repairs
// to objects only the deleted page used. Its integrity baseline had needed
// the same document: a pipeline of DeletePages(1) then RemediatePDFA at
// PDF/A-2b once measured the source, reported "page count changed from 41 to
// 40", and rolled back a remediation that had done nothing wrong, and
// remediating a redacted document was refused for "dropping" the text Redact
// had removed.
//
// Encryption stays out of the file, as out of every file [Writer.writeTempFile]
// writes: it describes the output. A file that cannot be written fails with
// [ErrRemediationUnverified], as the remediation's own temp files do, and an
// edit that cannot be applied fails as [Writer.WriteTo] would fail on it.
//
// It returns undo, which a remediation that fails calls to put the Writer back
// as it was: the edits queued again, over the document they were queued
// against, so an edit queued after the failure names the pages it would have
// named before. A Writer materializes before its one remediation, when it
// still edits its source.
//
// # Corpus evidence
//
//   - All corpora: over 36 files sampled across govdocs, pdfjs, verapdf,
//     pdf20, pdfcpu and litho, a stamp, an attachment, a rotation, a page
//     deletion or a metadata edit then a PDF/A-2b or PDF/UA-1 remediation
//     (316 runs, 388 with the unedited control): every output validates to
//     the reported residual before and after, and no residual changes rule.
//   - All corpora: the fixes reported change in 55 of those runs, each toward
//     the edited document: the stamp's transparency gets its blending space
//     and its font a ToUnicode map, a PDF/UA-1 structure tree counts the pages
//     a deletion left, and the repairs of objects only the deleted page used
//     are no longer claimed.
//   - All corpora: with no edit queued, all 72 reports are unchanged.
func (w *Writer) materialize(ctx context.Context, method string) (undo func(), err error) {
	if len(w.mutations) == 0 && len(w.rewriteOverrides) == 0 && !w.trailerDirty && !w.decrypt {
		return func() {}, nil
	}
	return w.materializeNow(ctx, method)
}

// materializeNow writes the document as [Writer.materialize] does, with
// nothing queued as well: a full rewrite of an unedited document still draws
// its signed signatures into their pages (see
// [mutations.BakeSignaturesForRewrite]). method names the Writer method that
// reads the document, which a failure names.
func (w *Writer) materializeNow(ctx context.Context, method string) (undo func(), err error) {
	prevDropped := w.droppedSignatures.clone()
	path, err := w.writeTempFile(ctx, w, "litho-staged-*.pdf")
	if err != nil {
		w.droppedSignatures = prevDropped
		return nil, fmt.Errorf("writing the document Writer.%s reads: %w", method, err)
	}
	logger := w.reader.doc.Logger
	// The file is the Writer's once rebase makes it the document the Writer
	// edits, and Close removes it from then on. Until then it is removed
	// here, a panic in the reopening included.
	owned := false
	defer func() {
		if !owned {
			removeTempFile(logger, path)
		}
	}()
	next, err := w.reader.reopenFile(ctx, path)
	if err != nil {
		w.droppedSignatures = prevDropped
		return nil, fmt.Errorf("reopening the document Writer.%s reads: %w", method, err)
	}
	owned = true
	prevReader, prevMutations, prevOverrides := w.reader, w.mutations, w.rewriteOverrides
	prevFolded, prevTrailerDirty := w.folded, w.trailerDirty
	if err := w.rebase(next, path); err != nil {
		logger.Debug("remediate: releasing the previous document failed", slog.Any("err", err))
	}
	return func() {
		base, basePath := w.reader, w.basePath
		w.reader, w.basePath = prevReader, ""
		w.mutations, w.rewriteOverrides = prevMutations, prevOverrides
		w.folded, w.trailerDirty = prevFolded, prevTrailerDirty
		w.droppedSignatures = prevDropped
		if err := releaseOwnedReader(base, basePath); err != nil {
			logger.Debug("remediate: releasing the edited document failed", slog.Any("err", err))
		}
	}, nil
}

// evaluateRegression returns a non-empty reason describing the first
// observed regression; an empty string means the post-remediation sample
// is within tolerance of baseline. Each field guards on a positive
// baseline so an unreadable source (zero baseline) does not spuriously
// flag a post that has legitimate content.
//
// Text is weighed page by page when both samples count the same pages, the
// tolerance applying to each page: over the whole document, a repair that
// empties a few pages of a long one stays within it. A sample without
// per-page counts, or whose pages moved under [models.RegressionTolerance]
// AllowPageLoss, is weighed as a whole.
//
// # Corpus evidence
//
//   - litho/pdf fartext_1b.pdf: the aggressive clamp of its out-of-range
//     coordinates left page 1's "ABBA" unextractable, 4 of the document's
//     141 characters, which the whole-document rule let through at PDF/A-1a
//     and 1b; page by page it rolls the clamp back.
//   - litho/pdf fontcopies_2b.pdf: a repair at PDF/A-1a and 1b dropped five
//     of page 16's twelve codes no mapping gives a character, 5 of 126 over
//     the document; page by page the content tier rolls back, in both modes.
//   - verapdf, facturx: no fixture moves.
func evaluateRegression(baseline, post integritySnap, tol models.RegressionTolerance) string {
	if baseline.pageCount > 0 {
		if !tol.AllowPageLoss && post.pageCount != baseline.pageCount {
			return fmt.Sprintf("page count changed from %d to %d", baseline.pageCount, post.pageCount)
		}
		if tol.AllowPageLoss && post.pageCount > baseline.pageCount {
			return fmt.Sprintf("page count grew from %d to %d", baseline.pageCount, post.pageCount)
		}
	}
	if len(baseline.pageText) > 0 && len(baseline.pageText) == len(post.pageText) {
		for i, base := range baseline.pageText {
			minText := int(float64(base) * (1.0 - tol.MaxTextDropRatio))
			if base > 0 && post.pageText[i] < minText {
				return fmt.Sprintf("extracted text of page %d dropped from %d to %d characters (min %d)", i+1, base, post.pageText[i], minText)
			}
		}
	} else if baseline.textLen > 0 {
		minText := int(float64(baseline.textLen) * (1.0 - tol.MaxTextDropRatio))
		if post.textLen < minText {
			return fmt.Sprintf("extracted text dropped from %d to %d characters (min %d)", baseline.textLen, post.textLen, minText)
		}
	}
	if len(baseline.pageTree) > 0 && len(baseline.pageTree) == len(post.pageTree) {
		for i, base := range baseline.pageTree {
			minText := int(float64(base) * (1.0 - tol.MaxTextDropRatio))
			if base > 0 && post.pageTree[i] < minText {
				return fmt.Sprintf("text outside artifacts of page %d dropped from %d to %d characters (min %d)", i+1, base, post.pageTree[i], minText)
			}
		}
	}
	if baseline.imageCount > 0 {
		minImg := int(float64(baseline.imageCount) * (1.0 - tol.MaxImageDropRatio))
		if post.imageCount < minImg {
			return fmt.Sprintf("image count dropped from %d to %d (min %d)", baseline.imageCount, post.imageCount, minImg)
		}
	}
	return ""
}

// remediationRun runs one remediation engine against doc, queuing its repairs
// in alloc, with the fixers disabled names switched off (see
// [remediation.Options.Disabled]).
type remediationRun func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, disabled []string) (*remediation.Report, error)

// remediate runs one remediation engine for target against the document as
// the caller has staged it, written to a temp file first when anything is
// queued (see [Writer.materialize]), then gates the result: it serializes and
// reopens the output, revalidates it, and compares its integrity with the
// edited document's. A regression rolls back the content-tier fixers when they
// left a snapshot, and fails with [ErrRemediationBrokePDF], restoring the
// Writer, when there is none or the rollback does not recover the output. The
// result, rolled back or not, runs further rounds, up to maxRemediationRounds,
// while residuals remain and each round still fixes something (see
// [Writer.remediationRound]). When one is kept, the Writer writes its output
// from then on (see [Writer.rebase]). A temp file that any of these steps
// cannot write fails the run with [ErrRemediationUnverified], restoring the
// Writer.
//
// A run that succeeds ends the Writer's edits (see
// [Writer.refuseAfterRemediation]), and one on a Writer another run ended is
// refused. So is a run for a PDF/A profile after [Writer.Encrypt] or the
// [WithEncryption] given to [NewWriter], since ISO 19005 forbids encrypting its
// output, and one for PDF/UA-1 after an encryption asked for either way that
// bars extraction for accessibility, which ISO 14289-1, 7.16 forbids.
//
// The content-tier fixers a rollback discarded stay off in the later rounds,
// and the others run in them. The engine runs the content tier after every
// other fixer and snapshots the allocator between the two, so a rollback
// discards exactly the content tier's repairs: every other repair stays in the
// output, and Fixed lists it. The snapshot used to be taken at the first
// content-tier fixer in registry order, and a rollback also discarded the
// repairs of the structural and resource fixers registered after it, which
// Fixed still listed. The residual is the validation of the output kept last:
// a violation a rolled-back fixer claimed is in it when the output holds it.
// It used to be listed a second time from the claims of the rolled-back
// fixers.
//
// # Corpus evidence
//
//   - verapdf 6-1-7-1-t01-fail-a: carries a defect whose sole symptom is a
//     parser-level format violation. With the object cache still warm from
//     the baseline probe, remediation skipped it and over-reported the file as
//     fixed.
//   - pdfjs issue215.pdf and bug1749563.pdf: the font repairs of their
//     PDF/A-1b, PDF/A-2b and PDF/A-4 remediations, default and aggressive, are
//     rolled back, and so are those of the PDF/A-1b remediations of litho
//     glyphs_2b.pdf. The later rounds find nothing more to repair, and the
//     residual of bug1749563.pdf at PDF/A-1b goes from 60 violations to the 30
//     litho reports on the output. What litho and veraPDF 1.30 report on the
//     outputs, and their extracted text, do not change.
//   - All corpora: over the PDF/A-1b aggressive and PDF/A-2b default
//     remediations of the 2317 files under 3 MB of every corpus but verapdf
//     and facturx, only those three roll back, and no other PDF/A-1b report
//     changes.
func (w *Writer) remediate(
	ctx context.Context,
	target remediationTarget,
	tol models.RegressionTolerance,
	revalidate func(context.Context, *Reader) ([]error, error),
	run remediationRun,
) (*models.RemediationReport, error) {
	if w.closed {
		return nil, ErrWriterClosed
	}
	if err := w.refuseAfterRemediation(target.method); err != nil {
		return nil, err
	}
	if err := refuseWithoutKey(append([]*document.Document{w.reader.doc}, w.pageSources()...)...); err != nil {
		return nil, err
	}
	if w.defaults.pageSizeErr != nil {
		return nil, w.defaults.pageSizeErr
	}
	if target.pdfaClause != "" && w.encryptCfg != nil {
		return nil, fmt.Errorf("%w (%s): %s before Writer.%s", ErrPDFAForbidsEncryption, target.pdfaClause, w.encryptBy, target.method)
	}
	// The probes the remediation revalidates are never encrypted (see
	// writeTempFile), so its report could not list the violation an encryption
	// that bars accessibility adds to the output.
	if target.accessibilityClause != "" && w.encryptCfg != nil && !permitsAccessibility(w.encryptCfg.Permissions) {
		return nil, fmt.Errorf("%w (%s): %s before Writer.%s", ErrPDFUAForbidsBarringAccessibility, target.accessibilityClause, w.encryptBy, target.method)
	}
	// The probes are written without the options NewWriter was given, so the
	// remediation would judge an output the write then fills with a construct
	// the profile forbids.
	if target.xrefStreamClause != "" && w.defaults.writesXRefStream() {
		return nil, fmt.Errorf("%w (%s): %s given to NewWriter before Writer.%s", ErrPDFA1ForbidsObjectStreams, target.xrefStreamClause, w.defaults.xrefStreamOption(), target.method)
	}
	ctx, release, err := w.hold(ctx, rewriteCost)
	if err != nil {
		return nil, err
	}
	defer release()
	if target.begin != nil {
		target.begin()
	}
	// What a limit kept each validation of an output from checking, by the
	// path of the output it read, so the report gives the one of the output
	// that stands.
	uncheckedOf := make(map[string][]models.Unchecked)
	judge := revalidate
	revalidate = func(ctx context.Context, r *Reader) ([]error, error) {
		ctx, entries := compliance.WithUncheckedLedger(ctx)
		res, err := judge(ctx, r)
		if err == nil {
			uncheckedOf[r.filePath()] = entries()
		}
		return res, err
	}
	unmaterialize, err := w.materialize(ctx, target.method)
	if err != nil {
		return nil, err
	}
	// After materialize, so the page tree numbered is the one the engine
	// repairs: materialize writes the queued edits through writeToInternal,
	// which numbers the source's, and a write they left unchanged is a copy
	// of the source.
	if err := w.promotePageTree(ctx); err != nil {
		unmaterialize()
		return nil, err
	}
	doc := w.reader.doc
	alloc := writer.NewDocumentAllocator(ctx, doc)
	// A done ctx can stop the raw-byte augmentation short, and the allocator
	// then starts below objects the file defines.
	if err := ctx.Err(); err != nil {
		unmaterialize()
		return nil, fmt.Errorf("remediation canceled: %w", err)
	}

	baseline, baseErr := probeIntegrity(ctx, w.reader, target.structureText)
	if baseErr != nil {
		// Treat an unreadable source as a zero baseline: the user asked
		// litho to fix a broken PDF, so refusing at the door defeats the
		// purpose. The integrity gates below skip their comparisons when
		// baseline fields are zero, leaving reopen + revalidate as the
		// only post-checks.
		doc.Logger.Debug("remediate: baseline probe failed, regression gates disabled",
			slog.Any("err", baseErr))
		baseline = integritySnap{}
	}

	// Remember pre-remediate Writer state so a hard-fail can leave the
	// source untouched instead of wedging the Writer in a half-mutated
	// state that later WriteTo calls would honor. The trailer snapshot
	// undoes in-place mutations made by fixers such as trailer-id
	// (assigning a fresh /ID) or enforceInfoDictLimits (deleting /Info),
	// which otherwise persist on the document the Writer edits even when
	// remediation returns ErrRemediationBrokePDF. That document is the
	// Writer's own copy (see NewWriter), so the Reader it was built on never
	// sees them, failed run or not. Nothing is queued any more:
	// materialize wrote the queued edits into the document.
	preForceRewrite := w.forceRewrite
	preTrailerDirty := w.trailerDirty
	preRequiredVersion := w.requiredVersion
	preRewriteOverrides := w.rewriteOverrides
	preDropped := w.droppedSignatures.clone()
	preTrailerSnap := make(ast.PdfDict, len(doc.Index.Trailer))
	maps.Copy(preTrailerSnap, doc.Index.Trailer)
	restoreTrailer := func() {
		for k := range doc.Index.Trailer {
			delete(doc.Index.Trailer, k)
		}
		maps.Copy(doc.Index.Trailer, preTrailerSnap)
	}
	restorePreState := func() {
		w.forceRewrite = preForceRewrite
		w.trailerDirty = preTrailerDirty
		w.requiredVersion = preRequiredVersion
		w.rewriteOverrides = preRewriteOverrides
		w.droppedSignatures = preDropped
		restoreTrailer()
		unmaterialize()
	}
	temps := &remediationTemps{logger: doc.Logger}
	defer temps.removeAll()
	// cancelled ends a run whose caller gave up: nothing it serialized will
	// be written, so its temp file goes now rather than at Close, and the
	// Writer is put back as it was.
	cancelled := func(tmpPath string, err error) (*models.RemediationReport, error) {
		temps.remove(tmpPath)
		restorePreState()
		return nil, fmt.Errorf("remediation canceled: %w", err)
	}

	// probeIntegrity warmed the object cache with compliance mode off, so the
	// parser recorded no format violations for those objects. The compliance
	// pass inside run() collects parser-level format violations (stream keyword
	// EOL §6.1.7, header spacing §6.1.8/§6.1.9, hex string §6.1.6) only when an
	// object is parsed fresh with the flag on; a warm cache hit re-collects
	// nothing. Clear the caches here so run()'s validation re-parses under
	// compliance mode and sees a defect whose sole symptom is a format
	// violation. Otherwise remediation silently skips it and over-reports the
	// file as fixed. The document is the Writer's own, so no other goroutine
	// reads it: on the caller's Reader, the clear also dropped the format
	// violations a validation running beside it had recorded.
	doc.ClearCaches()

	report, err := run(ctx, alloc, doc, nil)
	if err != nil {
		// A fixer that ran before the failing one may have edited the
		// trailer in place.
		restorePreState()
		return nil, err
	}
	// fonts is the verdict on the fonts of the last pass that judged them,
	// which a later pass replaces: the output holds what that pass left.
	fonts, _ := fontVerdict(report, false)

	if len(alloc.Pending()) > 0 || report.NeedsFullRewrite || report.TrailerDirty {
		// Keep the allocator's pending map as the override source. WriteTo
		// seeds its write allocator from this map on the incremental path;
		// the full-rewrite path flows it through the copier via
		// FullRewriteConfig.Overrides. A previous implementation also
		// queued a mutation that did writeAlloc.AllocAt(srcObjNum, obj) for
		// every pending entry. That worked incrementally because source
		// and dst numbering are identical, but stomped the copier's
		// dst-namespace allocations during full rewrite and produced PDFs
		// whose trailer pointed at the wrong object. Seed via
		// rewriteOverrides only.
		w.rewriteOverrides = alloc.Pending()
	}
	if report.TrailerDirty {
		w.trailerDirty = true
	}

	if report.NeedsFullRewrite || rewritesRemediation(ctx, doc, len(alloc.Pending()) > 0 || report.TrailerDirty) {
		w.forceRewrite = true
	}
	if report.RequiredVersion != "" {
		w.requiredVersion = report.RequiredVersion
	}

	// Flattening transparency moves the probe's measures by design, and
	// keeps what they stand for. Text drawn at constant alpha 0, which
	// paints nothing, is drawn in rendering mode 3, which paints nothing
	// either (ISO 32000-1, 9.3.6), and which the default extraction leaves
	// out: text is then counted with invisible text on both sides. The
	// images whose pixels a composite now holds are no longer images of the
	// page: the baseline counts each composite as the images it replaced.
	// Any other loss still regresses.
	if len(report.Flattened) > 0 && baseErr == nil {
		rebased, err := probeIntegrityText(ctx, w.reader, true, baseline.tree)
		if err := ctx.Err(); err != nil {
			restorePreState()
			return nil, fmt.Errorf("remediation canceled: %w", err)
		}
		if err == nil {
			rebased.imageCount = max(0, rebased.imageCount-report.FlattenedImages)
			baseline = rebased
		}
	}

	// attemptResult tells an output that reopens, probes and revalidates
	// from one that fails any of those, a regression candidate eligible for
	// rollback.
	type attemptResult int
	const (
		attemptOK attemptResult = iota
		attemptBroken
	)

	// serializeAndProbe writes the currently-queued mutations to a fresh
	// temp file, reopens it, and samples both the profile residuals and an
	// integrity snapshot. The caller must os.Remove the returned tmpPath on
	// every branch except the happy path, where tmpPath is kept as
	// w.preSerializedPath. A temp file that cannot be written leaves no file
	// and comes back as unverified, wrapping ErrRemediationUnverified.
	serializeAndProbe := func() (tmpPath string, residuals []error, post integritySnap, outcome attemptResult, unverified error) {
		// writeTempFile serializes through writeToInternal: this is a probe
		// write to a temp file, not the caller's final output, so it must not
		// trip the single-use guard nor the sign/full-rewrite check
		// (remediation may set forceRewrite legitimately).
		tmpPath, writeErr := w.writeTempFile(ctx, w, "litho-remediate-*.pdf")
		if errors.Is(writeErr, ErrRemediationUnverified) {
			return "", nil, integritySnap{}, attemptBroken, writeErr
		}
		if writeErr != nil {
			doc.Logger.Debug("remediate: pre-serialization failed, treating output as broken",
				slog.Any("err", writeErr))
			return "", nil, integritySnap{}, attemptBroken, nil
		}
		temps.add(tmpPath)

		// The output is written. The objects the source's validation, the
		// fixers and the write parsed, and the decoded data the source cached
		// beside them, would stay in its caches while the output is reopened,
		// revalidated and probed, which is where a remediation holds the most
		// (two documents' parsed objects at once). They are released here.
		// What reads the source from here on parses afresh what it needs and
		// reads the same objects from the same bytes: a rollback's second
		// write, a later round's integrity baseline when it flattens
		// transparency, a write [Writer.WriteTo] makes again. Nothing reads
		// the source's record of format violations after the first round's
		// validation, and a remediation run starts by clearing it. The
		// document is the Writer's own (see [NewWriter]): no other goroutine
		// reads it, and the Reader the Writer was built on keeps its caches.
		doc.ClearCaches()

		r2, openErr := w.reader.reopenFile(ctx, tmpPath)
		if openErr != nil {
			doc.Logger.Debug("remediate: re-open failed", slog.Any("err", openErr))
			return tmpPath, nil, integritySnap{}, attemptBroken, nil
		}
		defer r2.Close()

		probe, probeErr := probeIntegrityText(ctx, r2, baseline.invisible, baseline.tree)
		if probeErr != nil {
			doc.Logger.Debug("remediate: post probe failed", slog.Any("err", probeErr))
			return tmpPath, nil, integritySnap{}, attemptBroken, nil
		}
		res, valErr := revalidate(ctx, r2)
		if valErr != nil {
			doc.Logger.Debug("remediate: re-validation failed", slog.Any("err", valErr))
			return tmpPath, nil, integritySnap{}, attemptBroken, nil
		}
		return tmpPath, res, probe, attemptOK, nil
	}

	tmpPath, residual, post, outcome, unverified := serializeAndProbe()
	if err := ctx.Err(); err != nil {
		return cancelled(tmpPath, err)
	}
	if unverified != nil {
		restorePreState()
		return nil, unverified
	}

	// Treat a broken output and a regression identically: both trigger
	// rollback when a content-tier snapshot exists, and hard-fail
	// otherwise.
	var trigger string
	switch outcome {
	case attemptBroken:
		trigger = "output failed to reopen or revalidate"
	case attemptOK:
		trigger = evaluateRegression(baseline, post, tol)
	}

	fixed := report.Fixed
	// rolledBack lists the fixes discarded by a rollback, and disabled the
	// content-tier fixers whose repairs were, which the later rounds skip.
	var rolledBack, disabled []string
	if trigger != "" {
		doc.Logger.Debug("remediate: regression detected",
			slog.String("reason", trigger),
			slog.Bool("rollback_eligible", report.ContentSnapshot != nil),
		)
		temps.remove(tmpPath)
		if report.ContentSnapshot == nil {
			restorePreState()
			return nil, fmt.Errorf("%w: %s", ErrRemediationBrokePDF, trigger)
		}

		// Roll back content-tier fixers only. The allocator mutates its
		// pending map in place, so the closure captured above still sees
		// a coherent view after Restore.
		alloc.Restore(*report.ContentSnapshot)

		tmpPath2, residual2, post2, outcome2, unverified2 := serializeAndProbe()
		if err := ctx.Err(); err != nil {
			return cancelled(tmpPath2, err)
		}
		if unverified2 != nil {
			restorePreState()
			return nil, unverified2
		}
		if outcome2 == attemptBroken {
			temps.remove(tmpPath2)
			restorePreState()
			return nil, fmt.Errorf("%w: output still unusable after rollback", ErrRemediationBrokePDF)
		}
		if reason2 := evaluateRegression(baseline, post2, tol); reason2 != "" {
			temps.remove(tmpPath2)
			restorePreState()
			return nil, fmt.Errorf("%w: %s (persisted after rollback)", ErrRemediationBrokePDF, reason2)
		}

		// Rollback succeeded. Content-tier fixes are discarded, and the
		// validation of the rolled-back output reports the violations they
		// claimed to handle.
		tmpPath, residual = tmpPath2, residual2
		fixed = keepFixedWithout(report.Fixed, report.ContentFixed)
		rolledBack = report.ContentFixed
		disabled = report.ContentFixers
		fonts, _ = fontVerdict(report, true)
		doc.Logger.Debug("remediate: rollback succeeded",
			slog.Int("kept_fixes", len(fixed)),
			slog.Int("rolled_back", len(report.ContentFixed)),
			slog.Any("disabled", disabled),
			slog.String("trigger", trigger),
		)
	}

	// Fix to fixpoint: a fixer can repair state that only becomes fixable
	// once an earlier round's output is serialized (a namespace rebind
	// exposing a now-reachable property, a structural fix unblocking a
	// metadata one). Each extra round runs on the previous round's file and is kept only
	// when it fixed something and survives the same probe-and-revalidate
	// gates; otherwise the previous round's output stands.
	keptLater := false
	// rewritten tells that the output standing is a full rewrite, which a
	// later round's rewrite repairs nothing of (see [repaired]).
	rewritten := w.forceRewrite
	// idle counts the rounds since the output standing was kept that
	// repaired nothing. Each of the target's engines gets one on that output
	// before the run ends: the engine of a pair that repaired nothing leaves
	// the other one a repair it deferred to its next round.
	idle := 0
	for round := 2; round <= target.maxRounds() && len(residual) > 0; round++ {
		next, ok, err := w.remediationRound(ctx, temps, tmpPath, run, disabled, revalidate, baseline, tol, rewritten)
		if err != nil {
			temps.remove(tmpPath)
			restorePreState()
			return nil, err
		}
		if next.fontsJudged {
			// A round that is not kept read the output that stands, so
			// what it left unembedded is what the output leaves.
			fonts = next.fonts
		}
		if !ok {
			idle++
			if idle < target.engineCount() {
				continue
			}
			break
		}
		idle = 0
		doc.Logger.Debug("remediate: extra round kept",
			slog.Int("round", round),
			slog.Int("fixes", len(next.fixed)),
			slog.Int("rolled_back", len(next.rolledBack)),
			slog.Int("residual", len(next.residual)))
		temps.remove(tmpPath)
		tmpPath, residual = next.path, next.residual
		w.droppedSignatures.add(next.dropped)
		fixed = append(fixed, next.fixed...)
		rolledBack = append(rolledBack, next.rolledBack...)
		disabled = append(disabled, next.disabled...)
		rewritten = rewritten || next.rewrote
		if next.baseline != nil {
			baseline = *next.baseline
		}
		keptLater = true
	}
	// A cancellation inside a round ends the loop as a round that fixed
	// nothing does, so it is told apart here, before the output is kept.
	if err := ctx.Err(); err != nil {
		return cancelled(tmpPath, err)
	}
	if keptLater {
		// A later round's repairs exist only in its output, so the Writer
		// writes that output from here on (see [Writer.rebase]).
		next, err := w.reader.reopenFile(ctx, tmpPath)
		if err != nil {
			temps.remove(tmpPath)
			restorePreState()
			return nil, fmt.Errorf("reopening the remediation output: %w", err)
		}
		// The Writer no longer writes doc, so the repairs made to its
		// trailer in place are undone.
		restoreTrailer()
		if err := w.rebase(next, tmpPath); err != nil {
			doc.Logger.Debug("remediate: releasing the previous remediation output failed", slog.Any("err", err))
		}
	}
	// The Writer owns the output from here on: WriteTo streams it, and
	// Close removes it when WriteTo does not.
	temps.forget(tmpPath)
	w.markPreSerialized(tmpPath)
	w.remediation, w.pdfaClause, w.accessibilityClause = target.method, target.pdfaClause, target.accessibilityClause
	w.xrefStreamClause = target.xrefStreamClause
	unchecked := uncheckedOf[filepath.Clean(tmpPath)]
	if unchecked == nil {
		unchecked = []models.Unchecked{}
	}
	return &models.RemediationReport{Fixed: dedupeFixes(fixed), Residual: residual, RolledBack: dedupeFixes(rolledBack), FontRefusals: fontRefusals(fonts), Unchecked: unchecked}, nil
}

// rewritesRemediation reports whether a remediation that edited doc writes
// its output as a full rewrite although its repairs need none.
//
// An incremental update keeps every object the remediation replaced in the
// file (ISO 32000-1, 7.5.6): the content stream the tagging marked again, and
// the bytes of what the profile forbids and the remediation removed, such as a
// JavaScript action or an embedded file, which the validated revision no
// longer reaches. A full rewrite leaves them out and writes the header of the
// profile's version. A signed document keeps the update, which leaves its
// signatures verifiable: a rewrite would drop them (ISO 32000-1, 12.8.1), and
// only [WithSignatureRemoval] allows that. A remediation that edited nothing
// leaves the file as it was.
func rewritesRemediation(ctx context.Context, doc *document.Document, edited bool) bool {
	return edited && !mutations.HasSignedSignatures(ctx, doc)
}

// fontVerdict returns the fonts a remediation pass left unembedded, with the
// ones it embedded when rolledBack says the writer discarded its content
// repairs, which the embeddings are among, and whether the pass judged the
// fonts at all ([remediation.Report.FontsJudged]).
func fontVerdict(rep *remediation.Report, rolledBack bool) ([]models.FontRefusal, bool) {
	if rep == nil || !rep.FontsJudged {
		return nil, false
	}
	out := slices.Clone(rep.FontRefusals)
	if rolledBack {
		for _, f := range rep.FontsEmbedded {
			out = append(out, models.FontRefusal{BaseFont: f.BaseFont, Object: f.Object, Err: remediation.ErrFontRolledBack})
		}
	}
	return out, true
}

// countRepairs counts the fixes that actually repaired something, ignoring the
// full-rewrite note, which every round re-emits while the formatting violation
// it claims remains unfixable.
func countRepairs(fixes []string) int {
	n := 0
	for _, fix := range fixes {
		if fix != remediation.FullRewriteNote {
			n++
		}
	}
	return n
}

// repaired reports whether a later round whose pass reported fixes and asked
// for a full rewrite when needsRewrite is set repairs something. The fixes
// count, but for the full-rewrite note (see [countRepairs]), which counts as
// well when the round's input, the output standing, is not a full rewrite
// already, rewritten false: the rewrite then repairs the formatting the
// incremental updates of that output carry. The first round of the PDF/A
// engine of a paired remediation ([WithPDFUA]) runs on the output of the
// PDF/UA one.
//
// # Corpus evidence
//
//   - litho/pdf extguards_2b: at PDF/A-2b with PDF/UA-1, the whole repair of the
//     first PDF/A round was the full rewrite of a stream whose /Length the
//     source got wrong (ISO 19005-2, 6.1.7.1 t1). The round was dropped as one
//     that fixed nothing, and the output kept the defect.
func repaired(fixes []string, needsRewrite, rewritten bool) bool {
	return countRepairs(fixes) > 0 || needsRewrite && !rewritten
}

// dedupeFixes drops repeated fix descriptions, keeping the first of each in
// order. A fixer that summarises its work in one sentence returns that same
// sentence in every round it runs.
func dedupeFixes(fixes []string) []string {
	if len(fixes) < 2 {
		return fixes
	}
	seen := make(map[string]bool, len(fixes))
	out := make([]string, 0, len(fixes))
	for _, fix := range fixes {
		if seen[fix] {
			continue
		}
		seen[fix] = true
		out = append(out, fix)
	}
	return out
}

// maxRemediationRounds bounds the fix-to-fixpoint loop, counting the main
// pass as round one. Anti-livelock guard, not spec-mandated: a fixer
// oscillation must terminate instead of looping, and two extra rounds cover
// the fixer-enables-fixer chains real documents exhibit.
//
// # Corpus evidence
//
//   - All corpora: two extra rounds resolve every fixer-enables-fixer chain
//     the corpora exhibit.
const maxRemediationRounds = 3

// roundResult is the output of a kept [Writer.remediationRound]: the temp
// file holding it, its residual validation findings, the fixes it applied,
// the fixes it rolled back, and the content-tier fixers whose repairs it
// rolled back.
type roundResult struct {
	path       string
	residual   []error
	fixed      []string
	rolledBack []string
	disabled   []string
	// dropped are the signatures the round's full rewrite left out, which a
	// first round written as an incremental update kept.
	dropped droppedRecord
	// fonts is the round's verdict on the fonts ([fontVerdict]), set with
	// fontsJudged whenever the round's pass judged them, kept or not.
	fonts       []models.FontRefusal
	fontsJudged bool
	// rewrote tells that the round's output is a full rewrite.
	rewrote bool
	// baseline, when set, is the integrity baseline the round measured its
	// output against because it flattened transparency, which the later
	// rounds measure theirs against (see [Writer.remediationRound]).
	baseline *integritySnap
}

// remediationRound reopens the serialized output at path and runs the
// remediation engine once more against it, with the fixers disabled names
// switched off. It returns ok=false (changing nothing) when the round fixes
// nothing, fails to serialize, or fails the integrity and regression gates.
// rewritten tells that path holds a full rewrite, which a full rewrite of the
// round repairs nothing of (see [repaired]).
//
// A round whose output regresses is rolled back as the first round is: the
// repairs of its content-tier fixers are discarded and those of the others
// kept, and the round is kept when what remains still fixes something and
// passes the gates, with those fixers named for the later rounds to disable.
//
// A round that flattened transparency is measured as the first round is (see
// [Writer.remediate]), against a baseline that counts invisible text and each
// composite as the images it replaced, which the later rounds then measure
// theirs against. One whose output still regresses runs again with the
// flattening disabled, as [Writer.remediateFlattening] runs a first round
// again, and lists the flattening as rolled back.
//
// A temp file the round cannot write is returned as an error wrapping
// [ErrRemediationUnverified], since it says nothing about the round. The
// files the round writes are recorded in temps, the one it keeps included.
//
// # Corpus evidence
//
//   - litho/pdf flattentext_2b: at PDF/A-1a and PDF/A-1b paired with PDF/UA-1, the
//     PDF/A engine flattens in the second round, which hides the text drawn at
//     alpha 0. Measured against the source's visible text, the round was
//     refused, and the output kept 62 and 63 PDF/A-1 violations that each
//     remediation alone fixes. It now passes litho and veraPDF 1.30.3 at both
//     profiles, and no other PDF/A-1 pair of the litho corpus moves.
func (w *Writer) remediationRound(
	ctx context.Context,
	temps *remediationTemps,
	path string,
	run remediationRun,
	disabled []string,
	revalidate func(context.Context, *Reader) ([]error, error),
	baseline integritySnap,
	tol models.RegressionTolerance,
	rewritten bool,
) (roundResult, bool, error) {
	logger := w.reader.doc.Logger

	r2, err := w.reader.reopenFile(ctx, path)
	if err != nil {
		logger.Debug("remediate: round reopen failed", slog.Any("err", err))
		return roundResult{}, false, nil
	}
	defer r2.Close()

	// The round repairs the output of the one before, which names every page
	// by reference unless it was a copy of a source that did not (see
	// [Writer.promotePageTree]). A done ctx stops the numbering as it stops
	// the round below.
	if err := r2.doc.PromoteDirectKids(ctx); err != nil {
		logger.Debug("remediate: numbering the round's pages written in /Kids failed", slog.Any("err", err))
		return roundResult{}, false, nil
	}
	alloc := writer.NewDocumentAllocator(ctx, r2.doc)
	// A done ctx can stop the raw-byte augmentation short, and the allocator
	// then starts below objects the file defines. The round ends as one that
	// fixed nothing, and the caller reports the cancellation after the loop.
	if ctx.Err() != nil {
		return roundResult{}, false, nil
	}
	rep, err := run(ctx, alloc, r2.doc, disabled)
	if err != nil || rep == nil {
		return roundResult{}, false, nil
	}
	// discarded is the result of a round that is not kept: its pass read
	// the output that stands, so its verdict on the fonts is that output's,
	// with any embedding it made discarded along with the round.
	discarded := func() roundResult {
		var r roundResult
		r.fonts, r.fontsJudged = fontVerdict(rep, true)
		return r
	}
	if !repaired(rep.Fixed, rep.NeedsFullRewrite, rewritten) {
		return discarded(), false, nil
	}

	// A round that flattened transparency is measured as the first round
	// measures one (see [Writer.remediate]): text counted with invisible
	// text, and each composite counted as the images it replaced. The first
	// round of the PDF/A engine of a paired remediation ([WithPDFUA]) is a
	// later round. A zero baseline, a source the probe could not read, stays
	// as it is, as the first round leaves it.
	unflattened := baseline
	var rebased *integritySnap
	if len(rep.Flattened) > 0 && baseline.pageCount > 0 {
		snap, err := probeIntegrityText(ctx, w.reader, true, baseline.tree)
		if err == nil {
			snap.imageCount = max(0, snap.imageCount-rep.FlattenedImages)
			baseline, rebased = snap, &snap
		}
	}
	// regressed ends a round whose output regressed for reason. One that
	// flattened transparency runs again with the flattening disabled, the
	// transparency set opaque as [Writer.RemediatePDFA] says, as
	// [Writer.remediateFlattening] remediates a first round again, and lists
	// the flattening as rolled back.
	regressed := func(reason string) (roundResult, bool, error) {
		if len(rep.Flattened) == 0 || slices.Contains(disabled, remediation.FlattenFixer) {
			logger.Debug("remediate: round regressed, keeping previous output", slog.String("reason", reason))
			return discarded(), false, nil
		}
		logger.Debug("remediate: round regressed with flattened transparency, running it without flattening", slog.String("reason", reason))
		retry, ok, err := w.remediationRound(ctx, temps, path, run, append(slices.Clone(disabled), remediation.FlattenFixer), revalidate, unflattened, tol, rewritten)
		if err != nil || !ok {
			return retry, ok, err
		}
		retry.rolledBack = append(slices.Clone(rep.Flattened), retry.rolledBack...)
		retry.disabled = append(retry.disabled, remediation.FlattenFixer)
		return retry, true, nil
	}

	// w2 writes r2 itself, not a copy: the round's repairs to the trailer are
	// in r2, and the round is r2's only reader.
	w2 := newWriterOn(r2)
	w2.rewriteOverrides = alloc.Pending()
	w2.trailerDirty = rep.TrailerDirty
	w2.forceRewrite = rep.NeedsFullRewrite || rewritesRemediation(ctx, r2.doc, len(alloc.Pending()) > 0 || rep.TrailerDirty)
	w2.requiredVersion = rep.RequiredVersion

	tmpPath, res, reason, err := w.writeRound(ctx, temps, w2, revalidate, baseline, tol)
	if err != nil {
		return roundResult{}, false, err
	}
	if reason == "" {
		kept := roundResult{path: tmpPath, residual: res, fixed: rep.Fixed, dropped: w2.droppedSignatures, rewrote: w2.forceRewrite, baseline: rebased}
		kept.fonts, kept.fontsJudged = fontVerdict(rep, false)
		return kept, true, nil
	}
	if rep.ContentSnapshot == nil {
		return regressed(reason)
	}

	// The allocator restores its pending map in place, which w2 writes from.
	alloc.Restore(*rep.ContentSnapshot)
	kept := keepFixedWithout(rep.Fixed, rep.ContentFixed)
	if !repaired(kept, rep.NeedsFullRewrite, rewritten) {
		return discarded(), false, nil
	}
	tmpPath, res, reason, err = w.writeRound(ctx, temps, w2, revalidate, baseline, tol)
	if err != nil {
		return roundResult{}, false, err
	}
	if reason != "" {
		return regressed(reason + " (persisted after rollback)")
	}
	result := discarded()
	result.path, result.residual, result.fixed, result.rolledBack, result.disabled = tmpPath, res, kept, rep.ContentFixed, rep.ContentFixers
	result.dropped, result.rewrote, result.baseline = w2.droppedSignatures, w2.forceRewrite, rebased
	return result, true, nil
}

// writeRound serializes the output of a remediation round w2 queues to a temp
// file, reopens it, and gates it as [Writer.remediate] gates the first round.
// It returns the temp file and its residual validation findings, or a reason
// the output was refused, after removing the file. A temp file that cannot be
// written is no verdict on the round: it is returned as an error wrapping
// [ErrRemediationUnverified]. The file is recorded in temps while it exists.
func (w *Writer) writeRound(
	ctx context.Context,
	temps *remediationTemps,
	w2 *Writer,
	revalidate func(context.Context, *Reader) ([]error, error),
	baseline integritySnap,
	tol models.RegressionTolerance,
) (string, []error, string, error) {
	logger := w.reader.doc.Logger

	tmpPath, err := w.writeTempFile(ctx, w2, "litho-remediate-round-*.pdf")
	if errors.Is(err, ErrRemediationUnverified) {
		return "", nil, "", err
	}
	if err != nil {
		logger.Debug("remediate: round serialize failed", slog.Any("err", err))
		return "", nil, "serialize failed", nil
	}
	temps.add(tmpPath)

	r3, err := w.reader.reopenFile(ctx, tmpPath)
	if err != nil {
		temps.remove(tmpPath)
		logger.Debug("remediate: round reopen of output failed", slog.Any("err", err))
		return "", nil, "output failed to reopen", nil
	}
	defer r3.Close()

	post, err := probeIntegrityText(ctx, r3, baseline.invisible, baseline.tree)
	if err != nil {
		temps.remove(tmpPath)
		return "", nil, "output failed the integrity probe", nil
	}
	if reason := evaluateRegression(baseline, post, tol); reason != "" {
		temps.remove(tmpPath)
		return "", nil, reason, nil
	}
	res, err := revalidate(ctx, r3)
	if err != nil {
		temps.remove(tmpPath)
		return "", nil, "output failed to revalidate", nil
	}
	return tmpPath, res, "", nil
}

// keepFixedWithout returns the subset of fixed that is not also present in
// rolledBack. The comparison is by exact description because the
// remediation engine emits stable, human-readable strings.
func keepFixedWithout(fixed, rolledBack []string) []string {
	if len(rolledBack) == 0 {
		return fixed
	}
	skip := make(map[string]int, len(rolledBack))
	for _, d := range rolledBack {
		skip[d]++
	}
	out := make([]string, 0, len(fixed))
	for _, d := range fixed {
		if skip[d] > 0 {
			skip[d]--
			continue
		}
		out = append(out, d)
	}
	return out
}

// remediationTemps records the temp files a remediation wrote and still owns,
// the outputs it judges, rolls back and runs further rounds on, until it
// removes each or hands the one it keeps to the Writer. [Writer.remediate]
// removes whatever the record still holds when it returns, which only a panic
// leaves there: every other way out removes its files itself. A panic
// unwinding through the remediation used to skip every removal, and the panic
// boundary of the public method turned it into an error with the files left
// in the temp directory for good.
type remediationTemps struct {
	logger *slog.Logger
	paths  []string
}

// add records path, a temp file the remediation wrote.
func (t *remediationTemps) add(path string) {
	if path != "" {
		t.paths = append(t.paths, path)
	}
}

// remove deletes path, a file the remediation no longer needs, and forgets
// it.
func (t *remediationTemps) remove(path string) {
	t.forget(path)
	removeTempFile(t.logger, path)
}

// forget stops recording path without deleting it, when the remediation hands
// the file to the Writer.
func (t *remediationTemps) forget(path string) {
	t.paths = slices.DeleteFunc(t.paths, func(p string) bool { return p == path })
}

// removeAll deletes every file the remediation still owns.
func (t *remediationTemps) removeAll() {
	for _, path := range t.paths {
		removeTempFile(t.logger, path)
	}
	t.paths = nil
}

// removeTempFile deletes path and logs a debug line if the removal fails.
// Temp-file cleanup is best-effort: the OS reclaims the file on restart
// and callers cannot do anything useful with the error at this point.
func removeTempFile(logger *slog.Logger, path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil {
		logger.Debug("remediate: removing temp file failed",
			slog.String("path", path),
			slog.Any("err", err))
	}
}

// markPreSerialized records the remediation temp file WriteTo streams. No
// edit can follow the remediation, so only what WriteTo itself adds can make
// the file stale (see [Writer.writeToInternal]).
func (w *Writer) markPreSerialized(path string) {
	w.preSerializedPath = path
}

// copyFromPreSerialized streams the pre-serialized temp file to dst and
// removes it afterward, whether or not the copy succeeds: a failed write
// leaves the Writer to re-serialize, as a stale file does.
func (w *Writer) copyFromPreSerialized(ctx context.Context, dst io.Writer) error {
	defer func() {
		if releaseErr := w.releasePreSerialized(); releaseErr != nil {
			w.reader.doc.Logger.Debug("writer: removing the remediation output failed", slog.Any("err", releaseErr))
		}
	}()

	f, err := os.Open(w.preSerializedPath) //nolint:gosec // Path is a temp file created by remediate, not user input.
	if err != nil {
		return fmt.Errorf("opening pre-serialized output: %w", err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			w.reader.doc.Logger.Debug("writer: closing the remediation output failed", slog.Any("err", closeErr))
		}
	}()
	stat, err := f.Stat()
	if err != nil {
		return fmt.Errorf("reading pre-serialized output size: %w", err)
	}
	return copySourceCancellable(ctx, dst, f, stat.Size())
}

// WriteTo serializes the modified document to dst. By default it emits an
// incremental update, appending a new xref and trailer to the original bytes.
// Pass [WithFullRewrite] to force a clean rewrite, or [WithWriteLogger] for
// structured logs covering every mutation, best-effort fallback, and
// write-engine decision.
//
// The options given to [NewWriter] apply first, and opts after them, so an
// option in opts overrides the same setting given to NewWriter. Every refusal
// below reads the options of both.
//
// WriteTo drains the mutation queue into the Writer's copy of the document and
// leaves the [Reader] the Writer was built on as it was. It is single-use:
// after it produces output successfully it returns [ErrWriterConsumed] on every
// subsequent call. To produce another output, create a new Writer, on the same
// Reader if you like. After [Writer.Close] it returns [ErrWriterClosed].
//
// After a remediation, WriteTo streams the temp file the remediation wrote and
// removes it, whether the write succeeds or not. A signature, an encryption, or
// a write option that shapes the serialization is not in that file. WriteTo
// then removes it and serializes afresh.
//
// The one exception is the output of a remediation that kept a later round,
// which the Writer serializes from. A failed write keeps it for the retry, and
// it goes once a write succeeds, or at [Writer.Close].
//
// The output of an encrypted source keeps the source's encryption: its
// /Encrypt dictionary, passwords, permissions, file key and first /ID string,
// each string, stream and embedded file encrypted under the crypt filter the
// source gives its class, and a metadata stream in the clear where the source
// sets /EncryptMetadata false. The source's handler draws the AES
// initialization vectors afresh. [Writer.Encrypt] or [WithEncryption]
// replaces that encryption, and [Writer.RemoveEncryption] or
// [WithEncryptionRemoval] writes in the clear, as a PDF/A remediation always
// does. An edit of an encrypted source that forces no full rewrite is an
// incremental update encrypted under the source's key (ISO 32000-1, 7.5.6):
// the objects it appends are encrypted as the source's are, and its trailer
// repeats the source's /Encrypt and /ID.
//
// WriteTo writes nothing, and returns the refusal, in these cases:
//
//   - A call was refused after a remediation ([ErrEditAfterRemediation]).
//   - The source's encryption uses a security handler or crypt filter method
//     litho cannot write, which is not the standard handler with RC4, AES or
//     Identity filters, and neither [WithEncryptionRemoval] nor
//     [WithEncryption] replaces it ([ErrUnsupportedEncryption]), or it writes
//     streams in the clear beside enciphered strings and [WithObjectStreams]
//     would pack those strings into a stream.
//   - A PDF/UA-1 remediation would keep a source encryption whose permissions
//     bar extraction for accessibility ([ErrPDFUAForbidsBarringAccessibility]).
//   - [WithEncryption] asks to encrypt the output of a PDF/A remediation
//     ([ErrPDFAForbidsEncryption]).
//   - [WithEncryption] asks to encrypt the output of a PDF/UA-1 remediation
//     with permissions that bar extraction for accessibility
//     ([ErrPDFUAForbidsBarringAccessibility]).
//   - [WithObjectStreams] or [WithXRefStream] asks to write the output of a
//     PDF/A-1 remediation with a cross-reference stream
//     ([ErrPDFA1ForbidsObjectStreams]).
//
// Signing ([Writer.Sign]) is incompatible with a new encryption and with
// decryption ([Writer.Encrypt], [Writer.RemoveEncryption], [WithEncryption],
// [WithEncryptionRemoval]). Combining them returns
// [ErrSignFullRewriteIncompatible] instead of silently dropping the requested
// operation.
//
// A full rewrite is signed. That covers [WithFullRewrite], an edit or a
// remediation whose output is a full rewrite, and a source litho repaired on
// reading. WriteTo writes that output and signs it in an incremental update on
// top (see [Writer.Sign]).
//
// Signing an encrypted source keeps its encryption (see [Writer.Sign]). It
// returns the same error when the output would not keep it: after a PDF/A
// remediation, which writes in the clear, and in a [Pipeline] after a Merge of
// an encrypted document.
//
// After [Writer.Redact], WriteTo checks the output against every removed string
// before writing a byte. It returns [ErrRedactionRefused] or
// [ErrRedactionIncomplete] rather than write a file that still holds one.
//
// A full rewrite leaves out the signatures of the document it rewrites, because
// each covers bytes the rewrite moves (ISO 32000-1, 12.8.1). The appearance of
// each signed widget is drawn into its page, and [Writer.DroppedSignatures]
// names what the output left out. An incremental update keeps every signature.
//
// A full rewrite writes the catalog, every page tree node and every page with
// the entries ISO 32000-1, 7.7.2 and 7.7.3 require of them. It derives them
// from the page tree the Reader reads, where the source lacks one or states a
// wrong one. A page no node gives a media box is written US Letter, the size
// readers assume for it. An incremental update writes them into the objects it
// writes, and leaves the others as the source has them.
func (w *Writer) WriteTo(ctx context.Context, dst io.Writer, opts ...WriteOption) (err error) {
	defer recoverToError(w.logger(), "Writer.WriteTo", &err)
	if w.closed {
		return ErrWriterClosed
	}
	if w.consumed {
		return ErrWriterConsumed
	}
	if w.refused != nil {
		return w.refused
	}
	// A document with no page tree to reach (ISO 32000-1, 7.7.3) is no PDF a
	// viewer opens, whatever the edits: refuse it rather than write it
	// through.
	if err := checkPageTree(ctx, w.reader.doc); err != nil {
		return err
	}
	// Every guard and every write below reads the options NewWriter was given
	// under the ones passed here: a guard that read opts alone let an option
	// given to NewWriter past it, and NewWriter's encryption was dropped.
	opts = w.writeOptions(opts)
	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.pageSizeErr != nil {
		return cfg.pageSizeErr
	}
	// A remediation that rewrote the document dropped its signatures already
	// (see [Writer.DroppedSignatures]).
	if err := cfg.refuseDropping(w.droppedSignatures); err != nil {
		return err
	}
	// Refused whether or not the write would end up a full rewrite: an option
	// that packs only when the write happens to rewrite would leave the
	// conformance of the output to how much the remediation repaired.
	if w.xrefStreamClause != "" && cfg.writesXRefStream() {
		return fmt.Errorf("%w (%s): %s after Writer.%s", ErrPDFA1ForbidsObjectStreams, w.xrefStreamClause, cfg.xrefStreamOption(), w.remediation)
	}
	// The guard below reads the encryption WithEncryption asks for as well as
	// w.encryptCfg, the one Encrypt or NewWriter asked for: reading only the
	// latter would let Sign + WithEncryption past it and silently drop one of
	// the two. It reads the encryption of a pipeline intermediate too, which
	// is written in the clear, since the pipeline's output owes it (see
	// inTheClear). The Writer takes it only once the guard passes, so a
	// refused write leaves the Writer as it was: it used to keep the
	// encryption, and a retry without the option was refused or encrypted all
	// the same.
	var encrypt *models.EncryptConfig
	if cfg.encrypt != nil {
		internal := *cfg.encrypt
		encrypt = &internal
	}
	if encrypt != nil {
		if w.pdfaClause != "" {
			return fmt.Errorf("%w (%s): WithEncryption after Writer.%s", ErrPDFAForbidsEncryption, w.pdfaClause, w.remediation)
		}
		if w.accessibilityClause != "" && !permitsAccessibility(encrypt.Permissions) {
			return fmt.Errorf("%w (%s): WithEncryption after Writer.%s", ErrPDFUAForbidsBarringAccessibility, w.accessibilityClause, w.remediation)
		}
	}
	// Signing an encrypted source whose output does not keep its encryption
	// is also rejected (see signsEncrypted). A full rewrite the caller, an
	// edit or a remediation asks for is not: its output is signed on top, see
	// writeSignedRewrite.
	if (w.signer != nil || w.timestamp != nil) && (w.encryptCfg != nil || encrypt != nil || w.decrypt || (w.signsEncrypted() && w.keptEncryption(cfg) == nil)) {
		return ErrSignFullRewriteIncompatible
	}
	if err := w.refuseDroppingForeignEncryption(cfg, encrypt); err != nil {
		return err
	}
	// The source's encryption, kept, must allow what the remediation's
	// profile requires as a requested one must.
	if keep := w.keptEncryption(cfg); keep != nil && encrypt == nil && w.accessibilityClause != "" && !permitsAccessibility(int32(keep.PermissionFlags())) { //nolint:gosec // /P is a 32-bit flag field reinterpreted as-is.
		return fmt.Errorf("%w (%s): the source's encryption after Writer.%s; pass WithEncryptionRemoval or WithEncryption", ErrPDFUAForbidsBarringAccessibility, w.accessibilityClause, w.remediation)
	}
	if encrypt != nil {
		w.encryptCfg = encrypt
		w.encryptBy = "WithEncryption given to Writer.WriteTo"
		w.forceRewrite = true
	}
	// WithTempDir passed here places the temp files this write makes, a
	// rewrite to sign or pages an insertion reads back, instead of the
	// directory NewWriter or a Pipeline gave the Writer.
	if cfg.tempDir != "" && cfg.tempDir != w.tempDir {
		tempDir := w.tempDir
		w.tempDir = cfg.tempDir
		defer func() { w.tempDir = tempDir }()
	}
	// A pipeline intermediate is written in the clear once the guards above
	// have read the encryption the Writer was asked for (see inTheClear). The
	// full rewrite Encrypt forced stays, so an encrypted source is not passed
	// through as the ciphertext it is.
	if cfg.inTheClear && w.encryptCfg != nil {
		encryptCfg := w.encryptCfg
		w.encryptCfg = nil
		defer func() { w.encryptCfg = encryptCfg }()
	}
	if w.rewritesForOptions(ctx, cfg) {
		opts = append(slices.Clone(opts), WithFullRewrite())
		cfg.fullRewrite = true
	}
	cost := updateCost
	if cfg.fullRewrite || w.signsARewrite() || w.rewritesUnderKeptEncryption(cfg) {
		cost = rewriteCost
	}
	ctx, release, err := w.hold(ctx, cost)
	if err != nil {
		return err
	}
	defer release()
	steps := w.signingSteps()
	var first *signingStep
	if len(steps) > 0 {
		first = &steps[0]
	}
	write := w.writeToInternal
	if first != nil && (cfg.fullRewrite || w.signsARewrite() || w.rewritesUnderKeptEncryption(cfg)) {
		write = w.writeSignedRewrite
	}
	// A failed write leaves the record as the remediation left it, since a
	// retry may write the output another way.
	dropped := w.droppedSignatures.clone()
	w.compactionSkipped = false
	// The write reads its options again from opts, so the record reaches its
	// compaction as an option.
	storeCompaction := cfg.recordCompaction()
	if cfg.compactionLog != nil {
		opts = append(slices.Clone(opts), withCompactionLog(cfg.compactionLog))
	}
	if err := w.writeSigned(ctx, dst, write, steps, opts...); err != nil {
		w.droppedSignatures = dropped
		return err
	}
	w.consumed = true
	if cfg.compactionSkipped != nil {
		*cfg.compactionSkipped = w.compactionSkipped
	}
	storeCompaction()
	if cfg.droppedSignatures != nil {
		*cfg.droppedSignatures = w.DroppedSignatures()
	}
	// Nothing reads the remediation output the Writer edited any more. A
	// failed write keeps it, since a retry serializes from it.
	if err := w.releaseBase(); err != nil {
		w.reader.doc.Logger.Debug("writer: releasing the remediation output failed", slog.Any("err", err))
	}
	return nil
}

// keptEncryption returns the security handler of the encrypted source whose
// encryption the output of a write with cfg keeps, nil when it keeps none: the
// source is not encrypted, or [Writer.RemoveEncryption], [Writer.Encrypt],
// [WithEncryption], [WithEncryptionRemoval] or a pipeline intermediate's
// clear write asks otherwise, or a PDF/A remediation wrote the document, whose
// profile forbids encryption (ISO 19005-2, 6.1.3). The source is the one the
// Writer was built on, not a temp file a remediation or a staged edit
// rebased it on, which is written in the clear.
func (w *Writer) keptEncryption(cfg writeOpts) *crypto.Handler {
	if w.decrypt || w.encryptCfg != nil || cfg.encrypt != nil || cfg.inTheClear || cfg.encryptionRemoval || w.pdfaClause != "" {
		return nil
	}
	return w.source.keptEncryption()
}

// rewriteEncryption returns how a full rewrite encrypts the output: under the
// encryption [Writer.Encrypt] or [WithEncryption] asked for, under keep, the
// source's handler (see [Writer.keptEncryption]), or in the clear.
func (w *Writer) rewriteEncryption(keep *crypto.Handler) *mutations.Encryption {
	switch {
	case w.encryptCfg != nil:
		return &mutations.Encryption{Config: w.encryptCfg}
	case keep != nil:
		return &mutations.Encryption{Keep: keep}
	}
	return nil
}

// signsARewrite reports whether the output a signature goes on is a full
// rewrite of the Writer's own making: an edit or a remediation's repairs force
// one, or the source is damaged. [Writer.WriteTo] adds the one [WithFullRewrite]
// asks for, and refuses the ones an encryption or a decryption forces before
// asking.
func (w *Writer) signsARewrite() bool {
	return w.forceRewrite || w.sourceDamaged()
}

// rewritesUnderKeptEncryption reports whether the output of a write with cfg
// keeps an encryption the document the Writer edits does not carry: that
// document is a copy a remediation, a staged edit or a [Pipeline] wrote in
// the clear from an encrypted source. An update appended to it would be in
// the clear, so the output is a full rewrite under the source's handler.
func (w *Writer) rewritesUnderKeptEncryption(cfg writeOpts) bool {
	return w.keptEncryption(cfg) != nil && !w.reader.doc.IsEncrypted
}

// reopenSigned returns the option a document the Writer wrote is read back
// with to be signed: under the encryption it keeps of its source, that
// source's handler opens it, which no password the Reader keeps could (see
// [withSecurityHandler]).
func (w *Writer) reopenSigned() OpenOption {
	return withSecurityHandler(w.source.keptEncryption())
}

// signsEncrypted reports whether the document a signature is asked for is
// encrypted: the source the Writer was built on, or the document it edits. A
// source a [Pipeline] reopened after a Split or a Merge of an encrypted
// document counts (see [Reader.derivesFromEncrypted]).
//
// The signature of an encrypted document is written in that document. Its
// ByteRange covers the bytes of the file (ISO 32000-1, 12.8.1), and every
// string of an encrypted file is encrypted under the file's key (ISO 32000-1,
// 7.6.1), those of the signature dictionary included: only the signature value
// in its /Contents is exempt (ISO 32000-2, 7.6.2). So a signature of such a
// document goes on an output that keeps its encryption, and [Writer.WriteTo]
// refuses it where the output keeps none (see [Writer.keptEncryption]).
//
// The source decides, not the document the Writer edits. A remediation edits
// a decrypted copy when an edit was queued before it or when it keeps a later
// round, and a refusal that read that copy let a signature asked for on the
// encrypted document go on a document the caller never asked to decrypt,
// depending on what was queued and on how many rounds the remediation kept.
// A pipeline's Split and Merge stages edit a decrypted copy the same way, so
// the document a later stage's Writer is built on answers for the encrypted
// one it came from.
//
// # Corpus evidence
//
//   - All corpora: litho opens 86 encrypted files, 84 of which remediate at
//     PDF/A-2b and PDF/UA-1. With a metadata edit queued before the
//     remediation, all 168 of those remediations were signed on the decrypted
//     copy, and without one 164 were refused and 2 signed: pdfjs
//     issue5909_original.pdf and issue7303.pdf at PDF/A-2b, whose remediation
//     keeps a later round.
func (w *Writer) signsEncrypted() bool {
	return w.source.derivesFromEncrypted() || w.reader.doc.IsEncrypted
}

// sourceDamaged reports whether the document the Writer edits is one the
// unsigned write rewrites in full as soon as it carries an edit.
//
// A cross-reference table litho rebuilt records offsets that are wrong, and a
// file with bytes before its header leaves readers disagreeing on what an
// offset counts from: ISO 32000-1, 7.5.2 puts the header first, and Acrobat
// counts from it where litho counts from the file start. An update appended to
// either carries the damage on, and a signature covers it.
func (w *Writer) sourceDamaged() bool {
	return w.reader.doc.Rebuilt || w.reader.doc.HeaderOffset > 0
}

// writeSignedRewrite writes the full rewrite the Writer queues to a temp file,
// unsigned, then signs that file in an incremental update on top, as a caller
// would by writing, reopening and signing. The signature covers every byte of
// the file but its own value (ISO 32000-1, 12.8.1), so it is written last, and
// a full rewrite renumbers every object, so the two cannot share one pass.
//
// After a remediation the unsigned write streams the output the remediation
// validated when nothing was queued since and the source needs no repair, so
// the signature goes on that very file. After an edit that forces a full
// rewrite, the unsigned write is the rewrite the same edits produce unsigned,
// byte for byte.
//
// It has the signature of [Writer.writeToInternal] so [Writer.WriteTo] can pick
// either; step is never nil here.
//
// # Corpus evidence
//
//   - All corpora: of 110 files sampled across the seven and remediated at
//     PDF/A-2b, 58 could be signed while a remediation that rewrites the file
//     refused, and 109 are now. The one left, pdfjs empty_protected.pdf, is
//     an encrypted source. Every signed output validates like the unsigned
//     remediated output and holds one signature, whose ByteRange covers the
//     file but its /Contents and which poppler's pdfsig reports valid.
//   - All corpora: of 108 other files sampled across the seven, 378 writes
//     that deleted a page, inserted one, flattened the form, cleared the
//     metadata or redacted were refused signed, and all 378 are signed now,
//     on top of the unsigned output byte for byte. poppler's pdfsig reports
//     each new signature valid, and qpdf finds nothing in a signed output it
//     does not find in the unsigned one.
//   - All corpora: of 132 files sampled across the seven, every write
//     asking for [WithFullRewrite] was refused signed, and all 132 are signed
//     now, on top of the unsigned rewrite byte for byte. poppler's pdfsig
//     reports each new signature valid, and qpdf finds nothing in a signed
//     output it does not find in the unsigned one.
func (w *Writer) writeSignedRewrite(ctx context.Context, dst io.Writer, step *signingStep, opts ...WriteOption) error {
	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	rewrite := opts
	if w.sourceDamaged() {
		// The unsigned write rewrites a damaged source only when it carries an
		// edit, and the signature is the edit here.
		rewrite = append(append([]WriteOption(nil), opts...), WithFullRewrite())
	}

	f, err := w.createTemp("litho-sign-*.pdf")
	if err != nil {
		return fmt.Errorf("creating the temp file to sign: %w", err)
	}
	path := f.Name()
	logger := w.reader.doc.Logger
	defer removeTempFile(logger, path)
	writeErr := w.writeToInternal(ctx, f, nil, rewrite...)
	if closeErr := f.Close(); closeErr != nil && writeErr == nil {
		writeErr = fmt.Errorf("closing %s: %w", path, closeErr)
	}
	if writeErr != nil {
		return fmt.Errorf("writing the document to sign: %w", writeErr)
	}

	base, err := w.reader.reopenFile(ctx, path, w.reopenSigned())
	if err != nil {
		return fmt.Errorf("reopening the document to sign: %w", err)
	}
	defer func() {
		if closeErr := base.Close(); closeErr != nil {
			logger.Debug("writer: closing the document to sign failed", slog.Any("err", closeErr))
		}
	}()
	// A rewrite litho reads back only by repairing it would carry the damage
	// into the signed file, which is what rewriting it first avoids.
	if base.doc.Rebuilt || base.doc.HeaderOffset > 0 {
		return fmt.Errorf("the rewritten document to sign does not read back as written")
	}
	if cfg.logger != nil {
		base.doc.Logger = cfg.logger
	}
	if err := mutations.WriteWithSignature(ctx, dst, base.doc, step.signer, step.info, nil, nil, cfg.xrefStream, w.mediaBoxDefault(cfg)); err != nil {
		return step.fail(ctx, fmt.Errorf("signing the rewritten document: %w", err))
	}
	return nil
}

// passThroughChunk bounds how much of a pass-through copy runs between
// cancellation checks. Not spec-mandated: it trades a negligible number of
// extra loop iterations for the guarantee that a caller who cancels stops
// within a megabyte rather than after the whole file.
const passThroughChunk = 1 << 20

// copySourceCancellable streams the source to dst, honouring ctx.
//
// A write with nothing queued used to io.Copy the whole file in one call, which
// no cancellation could interrupt: every other path through writeToInternal
// stops on a cancelled context, so a caller could not rely on the contract, and
// a multi-gigabyte pass-through ran to completion regardless.
func copySourceCancellable(ctx context.Context, dst io.Writer, src io.ReaderAt, size int64) error {
	for off := int64(0); off < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := int64(passThroughChunk)
		if remaining := size - off; remaining < n {
			n = remaining
		}
		if _, err := io.Copy(dst, io.NewSectionReader(src, off, n)); err != nil {
			return err
		}
		off += n
	}
	return ctx.Err()
}

// promotePageTree gives each page tree node the document the Writer edits
// writes directly in a /Kids array an object number of its own, and has the
// node listing it name it by reference (see
// [document.Document.PromoteDirectKids]), before anything reads the page tree.
// Every edit then finds each page at an object number, as ISO 32000-1,
// 7.7.3.2, Table 29 asks of /Kids, and writes it there: a stamp, a rotation or
// a repair of a direct page was dropped, and a page tree rebuilt from the
// pages' references listed each direct page as object 0. Each entry point that
// reads the document runs it first; it runs once per document.
//
// # Corpus evidence
//
//   - All corpora: four files write a page directly in /Kids, litho
//     kidsrepair_1b.pdf and kidsarray_2b.pdf and pdfjs issue9105_other.pdf
//     and issue9540.pdf.
//   - litho/pdf kidsrepair_1b.pdf: mutate-stamp left its two direct pages
//     unstamped, and mutate-pages wrote a tree listing them as object 0:
//     litho read one page of four, qpdf warned "Pages tree includes
//     non-dictionary object", veraPDF could not parse the output, and the
//     rules the two pages fail left litho's rule set (6.2.5 t1 from PDF/A-2
//     on, 6.2.8 t1 and 6.4 t3 at PDF/A-1b). Every mutate-* cell of the file
//     now passes.
//   - pdfjs issue9540.pdf: its PDF/UA-1 and PDF/UA-2 remediations tagged the
//     direct page's content under a structure element whose /Pg was 0 0 R,
//     and kept 7.1 t3 and 8.2.2 t1 on litho and veraPDF alike. Numbered, the
//     page is tagged and both outputs pass both tools. The other 44
//     remediations of it, kidsrepair_1b.pdf and issue9105_other.pdf come out
//     as before on both tools.
//   - litho/pdf kidsarray_2b.pdf: mutate-flatten left the widget on a direct page,
//     mutate-autotag tagged its two direct pages with /Pg 0 0 R, and the
//     remediations left a direct page's /AA and, at PDF/UA-1 and PDF/UA-2,
//     the two pages untagged and without /Tabs, on both tools. Every
//     mutate-* cell now passes but the redaction, which refuses by design.
func (w *Writer) promotePageTree(ctx context.Context) error {
	if err := w.reader.doc.PromoteDirectKids(ctx); err != nil {
		return fmt.Errorf("numbering the pages written in /Kids: %w", err)
	}
	return nil
}

// appendPromotedPageTree queues in alloc each object the promotion of doc's
// page tree staged (see [Writer.promotePageTree]) that no edit replaced. An
// incremental update keeps the file's bytes, where the nodes still hold their
// kids directly, and the edits name the promoted kids by number.
func appendPromotedPageTree(alloc *writer.ObjAllocator, doc *document.Document) {
	promoted := doc.PromotedObjects()
	for _, objNum := range slices.Sorted(maps.Keys(promoted)) {
		if _, edited := alloc.Pending()[objNum]; !edited {
			alloc.AllocAt(objNum, promoted[objNum])
		}
	}
}

// writeBufferSize is the buffer [Writer.writeToInternal] wraps its destination
// in, the one a full rewrite is serialized through. It is a throughput
// choice, not a limit: the serializer writes a few bytes at a time, so the
// buffer decides how many of those become one syscall. 64 KiB is the usual
// page-cache friendly size and bounds the extra memory at a fixed amount
// regardless of document size.
const writeBufferSize = writer.BufferSize

// mediaBoxDefault returns what chooses the media box a write of the Writer
// given cfg gives a page that neither states nor inherits one a viewer uses
// (see [WithDefaultPageSize]): the sizes of the pages of its document and of
// the documents its insertions take pages from, then the default page size,
// the one cfg names, else the one [NewWriter] was given.
// The writes of the Writer's temp files pass no options, and size such a page
// as its output does.
func (w *Writer) mediaBoxDefault(cfg writeOpts) *document.MediaBoxDefault {
	fallback := cfg.pageSize
	if fallback == nil {
		fallback = w.defaults.pageSize
	}
	docs := append([]*document.Document{w.reader.doc}, w.pageSources()...)
	return &document.MediaBoxDefault{Docs: docs, Fallback: fallback}
}

// writeToInternal performs the serialization, signed with signer when it is
// not nil. [Writer.WriteTo] wraps it with the single-use guard and the
// sign/full-rewrite compatibility check, and passes the Writer's signer.
// Remediation calls this directly, with no signer, so its internal probe
// writes do not trip the single-use guard before the caller's real WriteTo.
//
// # Corpus evidence
//
//   - govdocs/pdf: write syscalls were 30% of a remediate run against an
//     unbuffered destination, since each round serializes the document to a
//     temp file to revalidate it.
func (w *Writer) writeToInternal(ctx context.Context, dst io.Writer, step *signingStep, opts ...WriteOption) (err error) {
	// The serializer emits a write per token: a dictionary key, a delimiter, a
	// number. Against an unbuffered destination every one of those is a
	// syscall, which dominated remediation, since each round serializes the
	// document to a temp file to revalidate it. Buffer here rather than at each
	// call site so the public Writer.WriteTo gets it too: a caller passing an
	// *os.File is the common case and would otherwise pay the same cost.
	buffered := bufio.NewWriterSize(dst, writeBufferSize)
	defer func() {
		if flushErr := buffered.Flush(); flushErr != nil && err == nil {
			err = fmt.Errorf("flushing output: %w", flushErr)
		}
	}()
	dst = buffered

	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}

	if err := w.promotePageTree(ctx); err != nil {
		return err
	}

	// Fast path: remediation already serialized the output to a temp file
	// for accurate residual validation. Stream from that file, but only
	// when it holds everything asked for: a signature, an encryption, or a
	// serialization-shaping write option is not in the temp file, and
	// streaming it would silently drop it. No edit can follow a remediation.
	// The remediation overrides persist in w.rewriteOverrides, so a fresh
	// serialization keeps the applied fixes.
	// The document the Writer edits may be a temp file written in the clear
	// from an encrypted source: the output is the source's, encrypted as it
	// is, so it is rewritten under its handler.
	keep := w.keptEncryption(cfg)
	if w.preSerializedPath != "" {
		stale := w.encryptCfg != nil || keep != nil ||
			step != nil ||
			cfg.fullRewrite || cfg.version != "" || cfg.xrefStream ||
			cfg.compacts() ||
			(cfg.pageSize != nil && !slices.Equal(cfg.pageSize, w.defaults.pageSize))
		if !stale {
			return w.copyFromPreSerialized(ctx, dst)
		}
		w.reader.doc.Logger.Debug("writer: pre-serialized remediation output is stale, re-serializing")
		if err := w.releasePreSerialized(); err != nil {
			w.reader.doc.Logger.Debug("writer: removing the stale remediation output failed", slog.Any("err", err))
		}
	}

	// Three source conditions make an incremental update unsafe. A rebuilt
	// cross-reference table means the recorded offsets are unusable, so
	// /Prev would chain into broken data. A non-zero header offset (junk
	// before %PDF) means readers disagree on the offset base: litho and
	// this writer use the physical file start, while Acrobat and veraPDF
	// resolve offsets relative to the header, so any appended section is
	// wrong for one convention (veraPDF rejects the mix outright). An
	// encrypted source whose output does not keep its encryption, decrypted
	// or encrypted anew, cannot take an update: the earlier revisions stay
	// under the old key. An update that keeps it is encrypted under the
	// source's key (see [mutations.IncrementalEncryption]). Force a full
	// rewrite in the three cases: it re-derives every offset, drops
	// pre-header junk, and writes the object graph in the clear or under the
	// encryption asked for.
	// A write with no edits stays a byte-identical pass-through, and the
	// signing path below is exempt: it is structurally incremental, so
	// Writer.WriteTo signs such a source through writeSignedRewrite, on top
	// of its rewrite, and rejects the unsafe sign combinations.
	hasEdits := len(w.mutations) > 0 || w.trailerDirty || len(w.rewriteOverrides) > 0 ||
		w.encryptCfg != nil || w.decrypt
	if hasEdits || step != nil || cfg.fullRewrite || w.forceRewrite {
		if err := refuseWithoutKey(append([]*document.Document{w.reader.doc}, w.pageSources()...)...); err != nil {
			return err
		}
	}
	if hasEdits && step == nil {
		if w.reader.doc.Rebuilt || w.reader.doc.HeaderOffset > 0 || (w.reader.doc.IsEncrypted && keep != w.reader.doc.Crypto) {
			cfg.fullRewrite = true
		}
	}
	// A redacted document is always rewritten in full, whatever cleared
	// forceRewrite since: an incremental update keeps every superseded object
	// in the file, the original content stream among them.
	if len(w.redactions) > 0 {
		cfg.fullRewrite = true
	}
	if w.rewritesUnderKeptEncryption(cfg) && step == nil {
		cfg.fullRewrite = true
	}

	// Swap the document logger for the duration of the write so every
	// internal call site that uses doc.Logger (mutations, copier, remediation)
	// routes through the caller's logger. The previous logger is restored on
	// return. The document is the Writer's own (see NewWriter), and no Writer
	// method runs concurrently with another, so no goroutine reads the field
	// while it is swapped. Swapping it on the caller's Reader raced every
	// goroutine reading that Reader.
	if cfg.logger != nil {
		prev := w.reader.doc.Logger
		w.reader.doc.Logger = cfg.logger
		defer func() { w.reader.doc.Logger = prev }()
	}
	logger := w.reader.doc.Logger

	logger.Debug("writer.WriteTo started",
		slog.Int("mutations", len(w.mutations)),
		slog.Bool("full_rewrite", cfg.fullRewrite || w.forceRewrite),
		slog.Bool("signer", step != nil),
		slog.Bool("xref_stream", cfg.xrefStream),
	)

	// WithVersion only takes effect on a full rewrite (it sets the output
	// header). Surface the no-op rather than dropping it silently so a
	// caller who passed it to an incremental write can see why the header
	// did not change.
	if cfg.version != "" && !cfg.fullRewrite && !w.forceRewrite {
		logger.Debug("WithVersion ignored: it applies only to a full rewrite; this write is incremental",
			slog.String("requested_version", cfg.version))
	}

	// The compaction options need the same notice for a stronger reason.
	// Packing, dedup and image recompression run inside the full-rewrite
	// engine, and writer.IncrementalConfig carries no field for any, so the incremental
	// path has nothing to honor them with. An ignored compaction produces a
	// file byte-identical to one written without the option, which a caller
	// cannot tell apart from compaction that ran and found nothing to save.
	if cfg.compacts() && !cfg.fullRewrite && !w.forceRewrite {
		w.compactionSkipped = true
		logger.Debug("compaction ignored: packing, dedup, image recompression and font subsetting apply only to a full rewrite; this write is incremental",
			slog.Bool("pack_object_streams", cfg.packObjectStreams),
			slog.Bool("dedup_streams", cfg.dedupStreams),
			slog.Bool("recompress_images", cfg.recompressImages),
			slog.Bool("compress_streams", cfg.compressStreams),
			slog.Bool("subset_fonts", cfg.subsetFonts),
			slog.Int("image_quality", cfg.imageQuality),
			slog.Float64("max_image_dpi", cfg.maxImageDPI))
	}

	// Signing requires its own two-pass incremental flow. It carries the
	// overrides as the incremental path below does: after a remediation that
	// kept one round they hold every repair, and signing without them wrote
	// the source back with only the signature added. The mutations a
	// redaction's overrides already hold are not applied again (see
	// [Writer.folded]).
	if step != nil {
		pending := w.unfoldedMutations()
		mutFuncs := make([]mutations.MutationFunc, len(pending))
		for i, m := range pending {
			mutFuncs[i] = func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
				return m.run(ctx, alloc, doc, w.folded+i)
			}
		}
		// The promoted page tree goes under the overrides, which build on it,
		// since the update names its pages by the numbers it gave them.
		overrides := w.reader.doc.PromotedObjects()
		if overrides == nil {
			overrides = w.rewriteOverrides
		} else {
			maps.Copy(overrides, w.rewriteOverrides)
		}
		return step.fail(ctx, keptEncryptionError(mutations.WriteWithSignature(ctx, dst, w.reader.doc, step.signer, step.info, overrides, mutFuncs, cfg.xrefStream, w.mediaBoxDefault(cfg))))
	}

	if cfg.fullRewrite || w.forceRewrite {
		// A full rewrite drops every signature of the documents it copies,
		// the Writer's and those its insertions took pages from (see
		// [mutations.BakeSignaturesForRewrite], [Writer.InsertPages]): decide
		// on them before writing.
		dropped := droppedSignaturesOf(ctx, append([]*document.Document{w.reader.doc}, w.pageSources()...)...)
		if err := cfg.refuseDropping(dropped); err != nil {
			return err
		}
		// Pre-apply mutations into a source-namespace allocator and hand
		// the results to the copier as overrides. Mutations resolve from
		// the source document and AllocAt source object numbers; running
		// them inside FullRewrite against its destination-numbered
		// allocator stomped unrelated copied objects and silently dropped
		// the edit (a page rotation landed on whatever object the copier
		// had renumbered into that slot).
		overrides := w.rewriteOverrides
		if pending := w.unfoldedMutations(); len(pending) > 0 {
			mutAlloc := writer.NewDocumentAllocator(ctx, w.reader.doc)
			// A done ctx can stop the raw-byte augmentation short, and the allocator
			// then starts below objects the file defines.
			if err := ctx.Err(); err != nil {
				return err
			}
			// Seed with the redaction overrides so a mutation queued after a
			// redaction builds ON its edits rather than against the untouched
			// source. The page mutations read through latestPageDict, so the
			// seeded object is the one they extend.
			//
			// This replaces a blanket "the overrides win at the same object
			// number", which silently dropped whatever the caller asked for.
			// Mutations queued BEFORE the redaction are already folded into
			// those overrides by Writer.Redact, and are not applied again (see
			// [Writer.folded]). No mutation follows a remediation's overrides.
			for objNum, obj := range w.rewriteOverrides {
				mutAlloc.AllocAt(objNum, obj)
			}
			for i, m := range pending {
				if err := m.run(ctx, mutAlloc, w.reader.doc, w.folded+i); err != nil {
					return err
				}
			}
			if len(mutAlloc.Pending()) > 0 {
				overrides = mutAlloc.Pending()
			}
		}
		// A signature copied into a rewrite covers bytes it no longer holds.
		// The drawing goes in before the redaction check, which scans what is
		// written.
		baked, err := mutations.BakeSignaturesForRewrite(ctx, w.reader.doc, overrides)
		if err != nil {
			return fmt.Errorf("drawing the signatures into their pages: %w", err)
		}
		enforced, enforceErr := w.enforceRedactions(ctx, baked)
		if enforceErr != nil {
			return enforceErr
		}
		overrides = enforced
		if err := mutations.FullRewrite(ctx, dst, mutations.FullRewriteConfig{
			Doc:              w.reader.doc,
			Encryption:       w.rewriteEncryption(keep),
			Decrypt:          w.decrypt,
			Version:          cfg.version,
			RequiredVersion:  w.requiredVersion,
			PageSources:      w.pageSources(),
			XRefStream:       cfg.xrefStream,
			Compact:          cfg.compactOptions(),
			Overrides:        overrides,
			MediaBoxFallback: w.mediaBoxDefault(cfg).Fallback,
		}); err != nil {
			return keptEncryptionError(err)
		}
		w.droppedSignatures.add(dropped)
		return nil
	}

	doc := w.reader.doc

	alloc := writer.NewDocumentAllocator(ctx, doc)
	// A done ctx can stop the raw-byte augmentation short, and the allocator
	// then starts below objects the file defines.
	if err := ctx.Err(); err != nil {
		return err
	}

	// Seed the overrides FIRST so a mutation queued after a redaction builds on
	// its edits instead of losing to them: the page mutations read through
	// latestPageDict, so the seeded object is the one they extend. Redaction
	// and remediation use source-namespace object numbers, which match this
	// allocator, so AllocAt with the same keys lands correctly.
	//
	// Seeding them last let them win at the same object number, which silently
	// dropped whatever the caller asked for. The full-rewrite branch above
	// orders it the same way for the same reason, and skips the same folded
	// mutations.
	for objNum, obj := range w.rewriteOverrides {
		alloc.AllocAt(objNum, obj)
	}

	for i, m := range w.unfoldedMutations() {
		if err := m.run(ctx, alloc, doc, w.folded+i); err != nil {
			return err
		}
		logger.Debug("mutation applied", slog.Int("index", w.folded+i))
	}

	// If no mutations produced pending objects AND the trailer was not
	// mutated in place, nothing has to be written. Otherwise the
	// incremental update below emits a fresh xref + trailer even when
	// the allocator is empty, preserving trailer-only fixes like /ID.
	if len(alloc.Pending()) == 0 && !w.trailerDirty {
		logger.Debug("no pending objects, copying source as-is")
		return copySourceCancellable(ctx, dst, doc.RawReader(), doc.FileSize())
	}
	appendPromotedPageTree(alloc, doc)
	// A page or node the update writes goes out with the entries ISO 32000-1
	// requires of it; the ones it does not write stay as the file has them.
	if err := mutations.CompleteWrittenPageTree(ctx, alloc, doc, w.mediaBoxDefault(cfg)); err != nil {
		return err
	}
	logger.Debug("incremental update",
		slog.Int("pending_objects", len(alloc.Pending())),
	)

	startXRef, err := document.FindStartXRef(doc.RawReader(), doc.FileSize())
	if err != nil {
		return fmt.Errorf("finding startxref: %w", err)
	}

	// Build the trailer from the existing one.
	trailer := make(ast.PdfDict, len(doc.Index.Trailer))
	for k, v := range doc.Index.Trailer {
		if k == "Prev" || k == "Size" {
			continue // managed by the incremental engine
		}
		trailer[k] = v
	}

	// Detect xref format: use xref streams if the source used them or if requested.
	useXRefStream := cfg.xrefStream
	if _, ok := doc.Index.Trailer["Type"]; ok {
		// If trailer has /Type, it was a xref stream.
		useXRefStream = true
	}

	// An object the edits left nothing referencing is not written, and is
	// deleted with a free entry (ISO 32000-1, 7.5.6), so the update does not
	// go on listing it as in use. A signed source is updated as before: deleting
	// an object of a signed revision is a change a certification signature's
	// permissions judge (12.8.2.2), and nothing here asks for it.
	freed, err := mutations.OrphanedObjects(ctx, doc, alloc, trailer)
	if err != nil {
		return err
	}
	if len(freed) > 0 && mutations.HasSignedSignatures(ctx, doc) {
		freed = nil
	}
	encrypt, err := mutations.IncrementalEncryption(doc, trailer)
	if err != nil {
		return keptEncryptionError(err)
	}

	return writer.WriteIncremental(ctx, dst, writer.IncrementalConfig{
		Source:          doc.RawReader(),
		SourceSize:      doc.FileSize(),
		StartXRefOffset: startXRef,
		Allocator:       alloc,
		Trailer:         trailer,
		UseXRefStream:   useXRefStream,
		Generation:      doc.ObjectGeneration,
		Freed:           freed,
		Encrypt:         encrypt,
	})
}

// Split extracts the specified 1-based pages from src into a new PDF document
// written to dst. Pages are included in the order given; duplicates are
// allowed to repeat a page. Pass [WithBookmarks] to control how the source
// outline is handled in the output (default: keep and remap existing,
// drop orphans). Pass [WithWriteLogger] to receive structured debug logs
// from the split engine.
//
// A page named more than once is a page of the output each time, a page
// object of its own: a page has one /Parent and one place in the page tree
// (ISO 32000-1, 7.7.3.3), so naming one object twice would give the output
// the page once. The copies draw from the same content streams and resources,
// all but a form XObject or an image that a structure key indexes, of which
// each copy has its own. Each copy has annotations of its own, whose /P names
// it, the widgets among them presenting a copy of their fields under the same
// names, as a [Merge] of a document with itself presents them. A link to
// another page of the output goes to that page. Each copy carries structure
// elements of its own, since an element and a structure key describe one page
// (14.7.4.4): the copies after the first join the tree as a later source's
// elements join a [Merge]'s. Each copy shows its page's label.
//
// The output of an encrypted src keeps its encryption, as [Writer.WriteTo]
// keeps it, unless [WithEncryption] asks for another or
// [WithEncryptionRemoval] for none.
//
// The form fields the extracted pages' widgets present stay fields of the
// output's form, but a signed signature field does not: its digest covers
// bytes of src the output does not hold (ISO 32000-1, 12.8.1). Its widget's
// appearance is drawn into the page content, as [Writer.FlattenForm] draws
// one, and the widget removed, so the page looks as it did. A widget a viewer
// does not display, or with no area as an invisible signature has, goes
// without drawing. An unsigned signature field stays a field that can be
// signed.
//
// Every page is written with the entries ISO 32000-1, 7.7.3.3, Table 30
// requires of a page, as a full rewrite writes them (see [Writer.WriteTo]).
//
// Each page keeps the label it displays in src: the output's page labels
// (ISO 32000-1, 12.4.2) are rebuilt for the pages it holds, in their order. A
// src with no page labels gives an output with none.
//
// The output carries the logical structure of the extracted pages (ISO
// 32000-1, 14.7): the structure elements describing content on them, with
// their ancestors, and the /ParentTree, /IDTree, /RoleMap, /ClassMap,
// /Namespaces and associated files of the tree's root. An element describing
// only pages left out goes, and so does one whose every kid went, since it
// describes nothing the output holds; the root's single Document element
// stays. A signed signature's drawing is tagged under the element that
// enclosed its widget. The pages of a source whose /ParentTree cannot be read
// whole are extracted without their structure.
//
// Split reads a copy of src's document, as a [Writer] edits one, so src is
// left as it was and other goroutines may read it meanwhile.
func Split(ctx context.Context, src *Reader, pages []int, dst io.Writer, opts ...WriteOption) (err error) {
	defer recoverToError(src.logger(), "pdf.Split", &err)
	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.pageSizeErr != nil {
		return cfg.pageSizeErr
	}
	if cfg.bookmarks != nil {
		if err := cfg.bookmarks.Generation.validate(); err != nil {
			return err
		}
	}

	ctx, release, err := holdCopies(ctx, src.doc)
	if err != nil {
		return err
	}
	defer release()
	// The split reads a copy of src's document, so the logger it swaps in, and
	// whatever the copy caches, stays out of src, which other goroutines may be
	// reading. Swapping the logger on src itself raced every one of them.
	if err := refuseWithoutKey(src.doc); err != nil {
		return err
	}
	shared, err := src.splitSource(ctx)
	if err != nil {
		return err
	}
	// The new file drops every signature of the source.
	dropped := src.droppedBySplit(ctx)
	src = shared.reader.fork()
	if cfg.logger != nil {
		src.doc.Logger = cfg.logger
	}
	src.doc.Logger.Debug("split started",
		slog.Int("pages", len(pages)),
	)
	if err := cfg.refuseDropping(dropped); err != nil {
		return err
	}

	version := cfg.version
	bookmarkCfg := buildSplitBookmarkConfig(src, cfg.bookmarks)
	storeCompaction := cfg.recordCompaction()
	if err := mutations.Split(ctx, src.doc, shared.document, pages, dst, version, cfg.xrefStream, cfg.compactOptions(), bookmarkCfg, cfg.outputEncryption(src.keptEncryption()), cfg.pageSize); err != nil {
		// Translate at the boundary so a caller can match with errors.Is
		// without importing pkg/internal.
		if errors.Is(err, mutations.ErrAttachmentTreeIncomplete) {
			return fmt.Errorf("%w: %w", ErrAttachmentTreeIncomplete, err)
		}
		return keptEncryptionError(err)
	}
	if cfg.droppedSignatures != nil {
		*cfg.droppedSignatures = dropped.list
	}
	if cfg.compactionSkipped != nil {
		*cfg.compactionSkipped = false
	}
	storeCompaction()
	return nil
}

// Merge combines multiple PDF documents into a single output written to dst.
// Pages are concatenated in order: all pages from sources[0], then all from
// sources[1], etc. Each source [Reader] must remain valid until Merge returns.
// Pass [WithBookmarks] to control how outlines from the sources are merged
// (default: concatenate with offset page indexes). Pass [WithWriteLogger] to
// receive structured debug logs from the merge engine (logs are emitted via
// the first source's document logger).
//
// An output of several sources cannot keep the encryption of each, so a
// source that is encrypted makes Merge return [ErrEncryptionDropped], a
// single source and one listed twice included, unless [WithEncryption] or
// [WithEncryptionRemoval] says what the output takes. Sources opened under
// different passwords are written under the single key WithEncryption
// supplies.
//
// Fields that share a fully qualified name across sources are one field of
// the output's form (ISO 32000-1, 12.7.3.2). A signed signature field is drawn
// into its page and leaves the form, as in [Split], and an unsigned one stays
// a field that can be signed. Every page is written with the entries ISO
// 32000-1, Table 30 requires of a page, as in [Split].
//
// Each page keeps the label it displays in its source (ISO 32000-1, 12.4.2).
// The pages of a source with no page labels show their page numbers in it,
// and an output none of whose sources has page labels has none.
//
// The output holds one structure tree over every tagged source (ISO 32000-1,
// 14.7). The first tagged source's tree is its top. A later source's elements
// go into its Document element when the roots of both hold one, so the root
// keeps the single Document ISO 14289-2, 8.2.5.2 asks for, and beside it
// otherwise. Each source's structure keys are numbered after the previous
// one's, so no two sources claim one /ParentTree entry, and a structure type,
// class or element identifier a later source defines otherwise than an
// earlier one is renamed in the later one. A source whose catalog names
// another language than the output's states it on its top-level elements. The
// pages of an untagged source stay outside the tree, and the output's
// /MarkInfo is the first source's, as its other catalog entries are.
//
// Merge reads a copy of each source's document, as [Split] does, so the
// sources are left as they were and other goroutines may read them
// meanwhile. One Reader may appear more than once in sources.
func Merge(ctx context.Context, sources []*Reader, dst io.Writer, opts ...WriteOption) (err error) {
	var lg *slog.Logger
	if len(sources) > 0 {
		lg = sources[0].logger()
	}
	defer recoverToError(lg, "pdf.Merge", &err)
	cfg := writeOpts{}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.pageSizeErr != nil {
		return cfg.pageSizeErr
	}
	if cfg.bookmarks != nil {
		if err := cfg.bookmarks.Generation.validate(); err != nil {
			return err
		}
	}

	docs := make([]*document.Document, len(sources))
	for i, src := range sources {
		docs[i] = src.doc
	}
	ctx, release, err := holdCopies(ctx, docs...)
	if err != nil {
		return err
	}
	defer release()
	// The merge reads a copy of each source's document, for the reason Split
	// does. A Reader passed twice is copied twice, and each copy reads it
	// alone.
	forks := make([]*Reader, len(sources))
	for i, src := range sources {
		forks[i] = src.fork()
		if err := refuseWithoutKey(src.doc); err != nil {
			return fmt.Errorf("source %d: %w", i, err)
		}
	}
	sources = forks
	if err := cfg.refuseDroppingEncryption("Merge", sources); err != nil {
		return err
	}
	if len(sources) > 0 && cfg.logger != nil {
		sources[0].doc.Logger = cfg.logger
	}
	if len(sources) > 0 {
		sources[0].doc.Logger.Debug("merge started",
			slog.Int("sources", len(sources)),
		)
	}

	mergeSources := make([]mutations.MergeSource, len(sources))
	for i, src := range sources {
		// As in Split, a page a copy writes directly in /Kids is numbered
		// there (see [Writer.promotePageTree]).
		if err := src.doc.PromoteDirectKids(ctx); err != nil {
			return fmt.Errorf("numbering the pages source %d writes in /Kids: %w", i, err)
		}
		pages, err := src.resolvePages(ctx)
		if err != nil {
			return fmt.Errorf("resolving pages from source %d: %w", i, err)
		}
		mergeSources[i] = mutations.MergeSource{
			Doc:   src.doc,
			Pages: pages,
		}
	}

	// The new file drops every signature of every source.
	for i, src := range sources {
		docs[i] = src.doc
	}
	dropped := droppedSignaturesOf(ctx, docs...)
	if err := cfg.refuseDropping(dropped); err != nil {
		return err
	}

	bookmarkCfg := buildMergeBookmarkConfig(sources, cfg.bookmarks)
	storeCompaction := cfg.recordCompaction()
	if err := mutations.Merge(ctx, mergeSources, dst, cfg.version, cfg.xrefStream, cfg.compactOptions(), bookmarkCfg, cfg.internalEncrypt(), cfg.pageSize); err != nil {
		// Translate at the boundary so a caller can match with errors.Is
		// without importing pkg/internal. A merge rebuilds one attachment tree
		// from every source, so a source the walk cannot read whole would lose
		// its attachments silently.
		if errors.Is(err, mutations.ErrAttachmentTreeIncomplete) {
			return fmt.Errorf("%w: %w", ErrAttachmentTreeIncomplete, err)
		}
		return err
	}
	if cfg.droppedSignatures != nil {
		*cfg.droppedSignatures = dropped.list
	}
	if cfg.compactionSkipped != nil {
		*cfg.compactionSkipped = false
	}
	storeCompaction()
	return nil
}

// buildSplitBookmarkConfig translates the public BookmarkOptions into the
// internal mutations.BookmarkConfig for a Split operation.
func buildSplitBookmarkConfig(src *Reader, opts *BookmarkOptions) mutations.BookmarkConfig {
	if opts == nil {
		cfg := mutations.DefaultSplitBookmarkConfig()
		cfg.TextElements = func(ctx context.Context, _ int, pageNum int) ([]models.TextElement, error) {
			return src.ExtractTextElements(ctx, pageNum)
		}
		return cfg
	}
	cfg := mutations.BookmarkConfig{
		Handling:              opts.Handling,
		OrphanPolicy:          opts.OrphanPolicy,
		PromoteOrphanChildren: opts.PromoteOrphanChildren,
		Generation:            generationToInternal(opts.Generation),
		TextElements: func(ctx context.Context, _ int, pageNum int) ([]models.TextElement, error) {
			return src.ExtractTextElements(ctx, pageNum)
		},
	}
	return cfg
}

// generationToInternal translates the public BookmarkGenerationOptions into
// the internal bookmarks.Options used by the auto-generation engine.
func generationToInternal(opts BookmarkGenerationOptions) bookmarks.Options {
	return bookmarks.Options{
		MaxDepth:                opts.MaxDepth,
		MinFontSizeRatio:        opts.MinFontSizeRatio,
		SkipHeaderFooter:        opts.SkipHeaderFooter,
		MaxTitleLength:          opts.MaxTitleLength,
		PreferStructureTree:     opts.PreferStructureTree,
		DetectNumbering:         opts.DetectNumbering,
		StripNumberingFromTitle: opts.StripNumberingFromTitle,
		Scorer:                  opts.HeadingScorer,
		ScoreThreshold:          opts.HeadingScoreThreshold,
	}
}

// buildMergeBookmarkConfig translates the public BookmarkOptions into the
// internal mutations.BookmarkConfig for a Merge operation.
func buildMergeBookmarkConfig(sources []*Reader, opts *BookmarkOptions) mutations.BookmarkConfig {
	textProvider := func(ctx context.Context, sourceIdx int, pageNum int) ([]models.TextElement, error) {
		if sourceIdx < 0 || sourceIdx >= len(sources) {
			return nil, ErrSourceIndexOutOfRange
		}
		return sources[sourceIdx].ExtractTextElements(ctx, pageNum)
	}
	if opts == nil {
		cfg := mutations.DefaultMergeBookmarkConfig()
		cfg.TextElements = textProvider
		return cfg
	}
	cfg := mutations.BookmarkConfig{
		Handling:       opts.Handling,
		WrapEachSource: opts.WrapEachSource,
		SourceLabels:   opts.SourceLabels,
		Generation:     generationToInternal(opts.Generation),
		TextElements:   textProvider,
	}
	return cfg
}
