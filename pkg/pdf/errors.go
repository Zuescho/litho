package pdf

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/filter"
	pdfimage "github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/internal/remediation"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/internal/semantics"
	"github.com/gotenberg/litho/pkg/internal/signature"
	"github.com/gotenberg/litho/pkg/internal/tagging"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Exported errors for granular error handling by consumers.
var (
	// ErrInvalidPassword is returned when the provided password does not
	// unlock the encrypted document. A document whose embedded files alone
	// are encrypted opens without it, and reading one of those files returns
	// it (see [WithPassword]).
	ErrInvalidPassword = crypto.ErrInvalidPassword

	// ErrNotAPDF is returned when the file does not start with a valid
	// %PDF- header.
	ErrNotAPDF = errors.New("not a valid PDF document (missing %PDF- header)")

	// ErrMalformedPDF is returned, wrapped with the reason, when a document
	// starts with a %PDF- header but its structure cannot be read past: no
	// document catalog reachable from the trailer (ISO 32000-1, 7.5.5 and
	// 7.7.2), or no page tree reachable from the catalog (7.7.3), after the
	// recovery litho attempts, which rebuilds a damaged cross-reference table
	// and scans the file for a catalog. A file cut short reads this way. Its
	// message reads "not a valid PDF document: <reason>". [Open] and
	// [OpenFile] return it when no catalog is found; a method that needs the
	// pages returns it when no page tree is.
	ErrMalformedPDF = document.ErrMalformedPDF

	// ErrInternalPanic is returned when an unexpected panic was recovered
	// while processing document bytes, at a public API boundary or on a
	// worker goroutine such as a compliance check group. Internal
	// code is not supposed to panic; this sentinel exists so a crafted or
	// corrupt input cannot crash the host process through a panic. A fatal
	// runtime error is not recoverable in Go, so a stack overflow or an
	// out-of-memory kill ends the process without ever producing this
	// error. The recovered value and a stack trace are logged at Error via
	// the document logger.
	ErrInternalPanic = document.ErrInternalPanic

	// ErrDamagedXRef is returned when the cross-reference table is
	// corrupted or missing and could not be reconstructed.
	ErrDamagedXRef = errors.New("damaged or missing cross-reference table")

	// ErrUnsupportedEncryption is returned when the document uses an
	// encryption algorithm or revision that this engine does not support.
	ErrUnsupportedEncryption = errors.New("unsupported encryption algorithm or revision")

	// ErrFontMissing is returned when a required font could not be
	// resolved or decoded during text extraction.
	ErrFontMissing = errors.New("required font is missing or failed to decode")

	// ErrRequiresOCR is returned when a page contains no digital text
	// and requires optical character recognition: the images it draws cover
	// at least 40 % of its CropBox (see [WithOCREngine]).
	ErrRequiresOCR = errors.New("page contains no digital text and requires optical character recognition")

	// ErrOCRFailed is returned when the OCR engine returns an error
	// during text extraction. Callers can use [errors.Is] to distinguish
	// engine failures from other extraction errors and decide whether to
	// retry with a different engine or skip the page.
	ErrOCRFailed = errors.New("OCR engine failed")

	// ErrImageNotFound is returned by [Reader.DecodeImage] when the page shows
	// no image under the requested name.
	ErrImageNotFound = errors.New("image not found on the page")

	// ErrImageNotDecodable is returned by [Reader.DecodeImage] when litho
	// cannot turn an image's samples into pixels: a filter it does not know, a
	// colour space or depth it does not handle, or damaged data. The message
	// carries the reason.
	ErrImageNotDecodable = errors.New("image cannot be decoded")

	// ErrRenderTooLarge is returned, wrapped, by [Reader.RenderPage] when the
	// render exceeds its budget. It does so in three cases:
	//
	//   - the page at the requested resolution holds more than
	//     [github.com/gotenberg/litho/pkg/models.Limits.MaxRenderPixels] pixels;
	//   - the clips it keeps at once hold more than eight times that;
	//   - its content runs more operators than one render allows.
	//
	// Raising MaxRenderPixels or lowering the resolution reads the first two.
	ErrRenderTooLarge = page.ErrTooLarge

	// ErrInvalidRenderOptions is returned, wrapped, by [Reader.RenderPage]
	// when [WithRenderDPI] is not positive and finite, [WithRenderTarget]
	// names no [github.com/gotenberg/litho/pkg/models.RenderTarget],
	// [WithRenderContent] holds a bit no
	// [github.com/gotenberg/litho/pkg/models.RenderContent] names,
	// [WithRenderBox] names no
	// [github.com/gotenberg/litho/pkg/models.RenderBox],
	// [WithRenderColorModel] names no
	// [github.com/gotenberg/litho/pkg/models.RenderColorModel], or
	// [WithRenderCMYKProfile] is given a profile litho cannot read CMYK
	// through or is given for an RGB render.
	ErrInvalidRenderOptions = page.ErrInvalidOptions

	// ErrFormFieldNotFound is returned, wrapped, by [Writer.WriteTo] when no
	// field has the name [Writer.SetFormField] gave: the interactive form's
	// /Fields (ISO 32000-1, 12.7.2) does not list it and no page carries a
	// widget of that name (12.5.6.19). A document with no form at all returns
	// it too. The message names the field. Nothing is written.
	ErrFormFieldNotFound = mutations.ErrFormFieldNotFound

	// ErrFormTooLarge is returned, wrapped, by a call that lists a form or
	// its signatures when the form passes a bound of its walk, and the call
	// returns no partial list: by [Reader.FormFields] and [Reader.FormData]
	// for more than 262,144 fields read from /AcroForm, or as many again
	// from the widgets the pages hold that it does not list, a field tree
	// more than 65 levels deep, XFA data past 16 MiB, or names, values,
	// calculate scripts, options and states, XFA data paths included, past a
	// sixteenth of
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxStreamBytes] of text;
	// by [Reader.ExtractSignatures] and [Reader.VerifySignatures] for a field
	// tree more than 65 levels deep or signature field names past that
	// sixteenth. [Writer.WriteTo] returns it instead of
	// [ErrFormFieldNotFound] for a [Writer.SetFormField] or
	// [Writer.SetFormFieldValues] whose field may lie past the depth its
	// search reads, the depth the listing reads: more than 65 levels of
	// /Fields, or a widget with more than 64 parents. [Writer.WriteTo],
	// [Split], [Merge], [Compose] and [Pipeline.WriteTo] return it, and
	// write nothing, for an output that drops the signatures of a document
	// whose list of them ([Writer.DroppedSignatures]) cannot be made whole
	// within those bounds, once [WithSignatureRemoval] allows the drop, and
	// with or without it for an output that would drop a form deeper than
	// the walk reads in which no signature was seen: one may lie below.
	// [Reader.HasSignatures] returns it for such a form rather than answer
	// no. A Reader opened with a larger MaxStreamBytes lists a form past the
	// text bound. [IsInvalidInput] reports it. The calls that list nothing
	// read such a form as they read any other: [Writer.FlattenForm] and the
	// other edits until the write, an incremental write, [Writer.Sign],
	// validation and remediation.
	ErrFormTooLarge = fieldname.ErrFormTooLarge

	// ErrFormFieldValue is returned, wrapped, by [Writer.WriteTo] when
	// [Writer.SetFormField] or [Writer.SetFormFieldValues] gave a field a value
	// it cannot hold: any value for a push button or a signature field, a state
	// no widget of a check box or radio button group shows, a value none of the
	// options of a list box or a non-editable combo box holds, or several
	// selections for a field that allows one. The message names the field and
	// what it takes. Nothing is written.
	ErrFormFieldValue = mutations.ErrFormFieldValue

	// ErrInvalidPageNumber is returned when a page number is outside the
	// valid range [1, pageCount]: by the [Reader] methods that take one, by
	// [Writer.Redact] and [Split], and by [Writer.WriteTo] for a page
	// [Writer.RotatePages], [Writer.DeletePages], [Writer.InsertPages],
	// [Writer.StampText], [Writer.StampImage], [Writer.StampPDF] or
	// [Writer.SetBookmarks] named, or an insertion position outside
	// [0, pageCount].
	ErrInvalidPageNumber = mutations.ErrInvalidPageNumber

	// ErrInvalidPageRange is returned, wrapped, by [ParsePageRanges] when a
	// page range specification is empty or malformed, names a page outside
	// the document, or selects no page.
	ErrInvalidPageRange = errors.New("invalid page range")

	// ErrInvalidRotation is returned when a rotation value is not a
	// multiple of 90.
	ErrInvalidRotation = errors.New("rotation must be a multiple of 90")

	// ErrEmptyPageList is returned by [Writer.DeletePages] when it receives an
	// empty page list. It is the only page operation that returns it: the
	// others document an empty list as every page.
	ErrEmptyPageList = errors.New("empty page list")

	// ErrPageCountMismatch is returned, wrapped, by [Writer.WriteTo] when the
	// layout [Writer.AddMissingLinks] was given has another page count than
	// the document.
	ErrPageCountMismatch = mutations.ErrPageCountMismatch

	// ErrNilSource is returned when a nil [Reader] is passed where a
	// source document is required, and, wrapped, by [Conversion.WriteTo]
	// for a nil Conversion or one made from a nil io.Reader, and by
	// [Pipeline.WriteTo] and [Pipeline.Validate] for a nil Conversion given
	// to [Pipeline.Convert]. It is the calling program's mistake, not its
	// input's: [IsInvalidInput] does not report it.
	ErrNilSource = errors.New("source reader is nil")

	// ErrNilDestination is returned, wrapped, by [Conversion.WriteTo] when
	// its destination is nil. Like [ErrNilSource], it is the calling
	// program's mistake: [IsInvalidInput] does not report it.
	ErrNilDestination = errors.New("destination writer is nil")

	// ErrEmptyText is returned when a text stamp has an empty string, and,
	// wrapped, by [Writer.WriteTo] for a bookmark [Writer.SetBookmarks] gave
	// an empty title.
	ErrEmptyText = errors.New("empty text")

	// ErrEmptyData is returned when image stamp data is empty.
	ErrEmptyData = errors.New("empty data")

	// ErrUnsupportedMimeType is returned when an image stamp uses an
	// unsupported MIME type.
	ErrUnsupportedMimeType = errors.New("unsupported MIME type")

	// ErrInvalidFont is returned when font data is too short or
	// structurally invalid.
	ErrInvalidFont = errors.New("invalid font data")

	// ErrInvalidImage is returned, wrapped, by [Writer.StampImage] when
	// [ImageStamp.Data] does not read as an image of its MimeType, and by
	// [Writer.WriteTo] when a PNG whose header reads has pixel data that does
	// not decode. Nothing is written in that case.
	ErrInvalidImage = mutations.ErrInvalidImage

	// ErrTextNotEncodable is returned, wrapped, by [Writer.StampText] when the
	// stamp uses a standard font and its text holds a character outside
	// WinAnsiEncoding (ISO 32000-1, Annex D.2), the encoding a standard font's
	// text is written in, and the stamp offers no other font. A font that
	// covers the text, given in [TextStamp.Font] or offered by
	// [TextStamp.Fonts], stamps it.
	ErrTextNotEncodable = mutations.ErrTextNotEncodable

	// ErrNoFontCovers is returned, wrapped with the characters no program
	// has, by [Writer.WriteTo] when a [FontSource] offers no program that
	// covers a line of text a stamp or a flattened field draws.
	ErrNoFontCovers = mutations.ErrNoFontCovers

	// ErrFlattenIncomplete is returned, wrapped with the field's name and the
	// reason, by [Writer.WriteTo] when [Writer.FlattenForm] cannot draw a
	// field's value into its page: a value no font covers, most often. Nothing
	// is written in that case.
	ErrFlattenIncomplete = mutations.ErrFlattenIncomplete

	// ErrNoPageLeft is returned, wrapped, by [Writer.WriteTo] when the
	// deletions [Writer.DeletePages] queued, together with the insertions
	// before them, leave the document no page. Nothing is written.
	ErrNoPageLeft = mutations.ErrNoPageLeft

	// ErrSourceIndexOutOfRange guards the text-element callback that
	// [Merge] hands to bookmark generation, which is the only place
	// it is produced. No exported method returns it: the callback's caller
	// logs the failure at Debug through the document logger and skips the
	// page, so the value never reaches a caller. The index it checks is a
	// loop variable over the same sources the callback captured, so it is
	// in range by construction. Split does not carry this guard at all,
	// because its own callbacks ignore the index.
	ErrSourceIndexOutOfRange = errors.New("source index out of range")

	// ErrWriterConsumed is returned by [Writer.WriteTo] when the Writer
	// has already produced output. A Writer is single-use: its mutations
	// drain into the Writer's copy of the document on the first successful
	// write, so a second write would re-apply an already-mutated state and
	// emit a corrupt document. Create a fresh Writer for each distinct
	// output: the [Reader] it is built on is left as it was.
	ErrWriterConsumed = errors.New("writer already consumed; create a new Writer")

	// ErrInvalidPageSize is returned by [Writer.WriteTo], [Split], [Merge],
	// [Compose], [Pipeline.WriteTo] and the remediation methods when
	// [WithDefaultPageSize] names a width or a height outside the page sizes
	// ISO 32000-1, Annex C.2, Table C.1 allows, 3 to 14,400 units, by
	// [Compose] when the page size it is given lies outside them, and,
	// wrapped beside [ErrInvalidConvertOptions], by a [Conversion] for a
	// [WithPaper] or [WithDefaultPaper] outside them.
	ErrInvalidPageSize = errors.New("invalid page size")

	// ErrInvalidPlacement is returned by [Compose] and [Pipeline.WriteTo]
	// when a [Placement] cannot be drawn: no placements, a nil Source, a Page
	// outside its source, a negative TargetPage or Scale, a TargetPage past
	// the pages a composition may hold, or a number that is not finite. The
	// message names the placement by its index and the problem.
	ErrInvalidPlacement = errors.New("invalid placement")

	// ErrInvalidStampPosition is returned by [Writer.StampText],
	// [Writer.StampImage], [Writer.StampPDF] and [Pipeline.WriteTo] when a
	// stamp's Position is none of the ones
	// [github.com/gotenberg/litho/pkg/models.StampPosition] lists, and by
	// [ParseStampPosition] for a name none of them has.
	ErrInvalidStampPosition = mutations.ErrInvalidStampPosition

	// ErrWriterClosed is returned by [Writer.WriteTo], [Writer.Redact] and
	// the remediation methods after [Writer.Close]. Close releases the
	// remediated output a Writer holds, and a later write cannot rebuild it
	// in full: the later remediation rounds ran against that output, not
	// against the Writer's queue.
	ErrWriterClosed = errors.New("writer closed; create a new Writer")

	// ErrSignFullRewriteIncompatible is returned by [Writer.WriteTo] when
	// [Writer.Sign] or [Writer.Timestamp] is combined with a new encryption or
	// a decryption of the output.
	//
	// It applies when Sign is combined with [Writer.Encrypt],
	// [Writer.RemoveEncryption], [WithEncryption] or [WithEncryptionRemoval].
	// It also applies with an encrypted source whose output keeps no
	// encryption of it: a PDF/A remediation, which writes in the clear, or a
	// [Pipeline] that merged it with other documents and reopened the result
	// in the clear.
	//
	// The signature of an encrypted document covers its encrypted bytes (ISO
	// 32000-1, 12.8.1), so it goes on the output under the source's own
	// encryption, in an incremental update encrypted under the source's key
	// (ISO 32000-1, 7.5.6), and this error does not apply to it.
	//
	// A full rewrite does not return it, despite the name. Full rewrites are
	// [WithFullRewrite], an edit that forces one ([Writer.DeletePages],
	// [Writer.InsertPages], [Writer.FlattenForm], [Writer.ClearMetadata],
	// [Writer.Redact]), and a remediation that changed an unsigned document
	// (see [Writer.RemediatePDFA]) or whose repairs need one, such as the
	// formatting a PDF/A profile requires of the header and of every object.
	// WriteTo writes the rewrite and signs it in an incremental update on top.
	ErrSignFullRewriteIncompatible = errors.New("sign is incompatible with encryption and decryption")

	// ErrSignaturesDropped is returned by [Writer.WriteTo], [Split], [Merge],
	// [Compose] and [Pipeline.WriteTo] when the output would leave out a
	// signature of an input and [WithSignatureRemoval] does not allow it.
	//
	// A signature's digest covers the bytes of the file it was made in (ISO
	// 32000-1, 12.8.1). A full rewrite, a split, a merge and a composition
	// move them, so no signature survives them (see
	// [github.com/gotenberg/litho/pkg/models.DroppedSignature]). An
	// incremental update keeps every signature and never returns it. Nothing
	// is written to the destination when it is returned.
	//
	// A signature counts whether or not it verifies or litho can read it, the
	// usage rights signature of the catalog /Perms included. A signature
	// dictionary with no signature bytes, a placeholder never signed, does not.
	ErrSignaturesDropped = errors.New("the output would drop the signatures of the input")

	// ErrEncryptionDropped is returned by [Merge], [Compose] and
	// [Pipeline.MergePipelines] when a source is encrypted, and by
	// [Writer.WriteTo] when [Writer.InsertPages] or [Writer.StampPDF] took
	// content from an encrypted Reader, and neither a new encryption
	// ([WithEncryption], [Writer.Encrypt]) nor a removal
	// ([WithEncryptionRemoval], [Writer.RemoveEncryption]) says what the
	// output takes.
	//
	// An output written from one encrypted source keeps its encryption (see
	// [Writer.WriteTo]). One written from several cannot keep each source's
	// key, and writing it in the clear would drop the protection a source
	// carries without the caller asking. A Writer's output keeps the
	// encryption of the Writer's own document at most, so content taken from
	// another encrypted Reader is refused whether that document is encrypted
	// or not. A [Pipeline] stage that merges a
	// document a Split or an edit of an encrypted document produced counts
	// that document as encrypted. Nothing is written to the destination when
	// it is returned.
	ErrEncryptionDropped = errors.New("the output would drop the encryption of an input")

	// ErrSignatureFieldUnavailable is returned by [Writer.WriteTo] when the
	// field [WithSignatureField] names cannot take the signature. Nothing is
	// written.
	//
	// The field cannot take the signature in these cases:
	//
	//   - a field of that name exists and is not a signature field;
	//   - a field of that name exists and is signed already;
	//   - a field of that name exists and carries a /Lock of an action ISO
	//     32000-1, Table 233 does not define, or one a document timestamp is
	//     asked to honour;
	//   - no field has the name and it holds a period, which a new root
	//     field's name cannot (ISO 32000-1, 12.7.3.2).
	ErrSignatureFieldUnavailable = mutations.ErrSignatureFieldUnavailable

	// ErrSignatureFieldLocked is returned by [Writer.WriteTo], with
	// [ErrSignatureFieldUnavailable], when a signature the document holds
	// locked the field the new signature would go in: its FieldMDP transform
	// (ISO 32000-1, 12.8.2.4, Table 256) names the field, or locks All, or
	// locks every field but the ones it excludes, a new field among them.
	// Signing the field would change it and invalidate that signature. A
	// document timestamp ([Writer.Timestamp]) in a new field is not refused:
	// it changes no field of the signed revision. Nothing is written.
	ErrSignatureFieldLocked = mutations.ErrSignatureFieldLocked

	// ErrSeedValueUnmet is returned by [Writer.WriteTo] when the signature
	// field [WithSignatureField] names requires, through its seed value
	// dictionary (ISO 32000-1, 12.7.4.5, Tables 234 and 235), what the
	// signature cannot be: another signature handler, subfilter or digest, a
	// reason other than the one [WithSignatureReason] gave, a certification
	// signature or legal attestations, revocation information inside the
	// SignedData, a timestamp with no authority named, or a signing
	// certificate, issuer, policy, subject or key usage the signer's does not
	// match. The message names the requirement. Nothing is written.
	ErrSeedValueUnmet = mutations.ErrSeedValueUnmet

	// ErrSignatureNotPAdES is returned by [Writer.WriteTo] under [WithPAdES]
	// when the SignedData a [github.com/gotenberg/litho/pkg/plugins.Signer]
	// other than the one of [NewSigner] returned is not the CAdES signature of
	// a PAdES baseline signature: it carries a signing-time attribute, or
	// lacks the content-type, message-digest or ESS signing-certificate one
	// (ETSI EN 319 142-1, 6.3, Table 1). It is also returned, with
	// [ErrSeedValueUnmet], when the seed values of the field
	// [WithSignatureField] names require a list of subfilters whose first
	// litho writes is ETSI.CAdES.detached, and that Signer's SignedData does
	// not qualify. Nothing is written.
	ErrSignatureNotPAdES = signature.ErrNotCAdES

	// ErrTimestampAuthority is returned by [Writer.WriteTo] when the RFC 3161
	// timestamp authority [WithTimestampAuthority] names gives no usable
	// token: it cannot be reached, refuses the request, or answers with a
	// token that does not verify, carries another nonce or imprints another
	// digest. Nothing is written.
	ErrTimestampAuthority = signature.ErrTimestampAuthority

	// ErrValidationData is returned by [Writer.WriteTo] under [WithLTV] when
	// a certificate of the signature's chains has no issuer litho can find,
	// or no OCSP response or CRL, fetched or given with [WithValidationData],
	// vouches for it. Nothing is written.
	ErrValidationData = signature.ErrValidationData

	// ErrCertificateRevoked is returned by [Writer.WriteTo] under [WithLTV]
	// when an OCSP response or a CRL reports a certificate of the signature's
	// chains revoked. Nothing is written.
	ErrCertificateRevoked = signature.ErrCertificateRevoked

	// ErrSignerKeyUnsupported is returned by [NewSigner], [ParseSignerPEM]
	// and [ParseSignerPKCS12] for a private key other than RSA or ECDSA on
	// P-256, P-384 or P-521.
	ErrSignerKeyUnsupported = signature.ErrSignerKeyUnsupported

	// ErrSignerKeyMismatch is returned by [NewSigner], [ParseSignerPEM] and
	// [ParseSignerPKCS12] when the private key is not the one of the signing
	// certificate, or when either is missing.
	ErrSignerKeyMismatch = signature.ErrSignerKeyMismatch

	// ErrSignerCertificateUsage is returned by [NewSigner], [ParseSignerPEM]
	// and [ParseSignerPKCS12] for a certificate whose key usage extension allows
	// neither digitalSignature nor nonRepudiation (RFC 5280, 4.2.1.3).
	ErrSignerCertificateUsage = signature.ErrSignerCertificateUsage

	// ErrSignerKeyEncrypted is returned by [ParseSignerPEM] for a password-
	// protected private key, an ENCRYPTED PRIVATE KEY block (RFC 5958) or a
	// legacy PEM block with a Proc-Type ENCRYPTED header (RFC 1421). Decrypt
	// it first, or build the key and call [NewSigner].
	ErrSignerKeyEncrypted = errors.New("private key is encrypted")

	// ErrSignerPEM is returned by [ParseSignerPEM] for input that holds no
	// certificate, no private key or more than one, or a block that does not
	// parse.
	ErrSignerPEM = errors.New("invalid signer PEM")

	// ErrSignerPKCS12 is returned by [ParseSignerPKCS12] for a key store that
	// does not parse, uses an algorithm or mode litho does not read, exceeds
	// a size or iteration cap, or holds no private key, more than one, or no
	// certificate.
	ErrSignerPKCS12 = errors.New("invalid signer PKCS #12 store")

	// ErrSignerPKCS12Password is returned by [ParseSignerPKCS12] when the
	// password does not verify the store's MAC or, in a store without one,
	// does not decrypt it.
	ErrSignerPKCS12Password = errors.New("incorrect PKCS #12 password")

	// ErrEncryptedNotAuthenticated is returned by [Writer.WriteTo], the
	// remediations, [Split], [Merge] and [Compose] when a source document was
	// opened without the password its embedded files are encrypted under (see
	// [WithPassword]): they can neither be decrypted nor encrypted again, and
	// litho does not leave them out. A write with nothing to change copies the
	// file as it is. Reopen the document with [WithPassword] before writing.
	ErrEncryptedNotAuthenticated = errors.New("source document is encrypted and not authenticated; reopen with WithPassword before writing")

	// ErrPasswordRejected is returned by [Writer.WriteTo] when an
	// [github.com/gotenberg/litho/pkg/models.EncryptAES256] password of
	// [WithEncryption] or [Writer.Encrypt] is one SASLprep (RFC 4013) rejects:
	// it holds a control, private-use, non-character or other prohibited
	// character, fails the bidirectional checks, holds a code point Unicode
	// 3.2 leaves unassigned, or is not valid UTF-8. ISO 32000-2, 7.6.4.3.3
	// prepares the password with SASLprep, so a reader that does could never
	// open the output. Nothing is written.
	ErrPasswordRejected = crypto.ErrPasswordRejected

	// ErrRedactionRefused is returned by [Writer.Redact] when a region selects
	// content that cannot be removed exactly.
	//
	// The causes are:
	//
	//   - a text run the region covers only partly that cannot be split at its
	//     glyphs;
	//   - a painted path that straddles the region and cannot be cut and
	//     clipped at it;
	//   - a stroke whose width cannot be read;
	//   - a path that took part in a clip;
	//   - a shading paint (sh) the region may reach;
	//   - content drawn by a form XObject;
	//   - an image whose samples cannot be rewritten;
	//   - an image also painted where the regions do not cover the same
	//     samples (blanking rewrites the image, so that other place would lose
	//     them too);
	//   - a removed run whose advance later text depends on and cannot be
	//     kept.
	//
	// Removing more than was asked changes the page outside the region.
	// Reporting success over content still in the file is worse than refusing.
	// litho therefore refuses and names the construct. The [Writer] is left
	// exactly as it was.
	//
	// [Writer.WriteTo] returns it too when a region it re-applies at write
	// time, over a page a later stage rebuilt, can no longer be removed
	// exactly.
	ErrRedactionRefused = errors.New("redaction refused: the region covers content that cannot be removed exactly")

	// ErrRedactionIncomplete is returned by [Writer.Redact] when the
	// document-wide passes ran but the verification scan still found a copy of
	// a removed string, or could not read an object and so cannot prove it
	// clean. Clearing a page is not clearing a document: the same text lives
	// in the structure tree, annotation values, outlines and metadata.
	// [github.com/gotenberg/litho/pkg/models.RedactReport.SurvivingCopies] and
	// [github.com/gotenberg/litho/pkg/models.RedactReport.UnreadableObjects]
	// name where, and the [Writer] is left untouched so a caller that ignores
	// the error cannot write a half-redacted document. [Writer.WriteTo]
	// returns it, writing nothing, when a removed string survives in the
	// output it is about to write, for example one a later stage put back.
	ErrRedactionIncomplete = errors.New("redaction incomplete: a copy of the removed text survives in the document")

	// ErrRedactionPixelCheck is returned by [Writer.Redact], unless
	// [WithoutRedactionPixelCheck] skips its pixel check, when a rendering of
	// a redacted page still
	// paints something other than paper or a blanked image inside a region,
	// or changed outside the regions, or when the page could not be rendered
	// to tell. The error is a [*RedactionPixelError] naming the page, the
	// region and where, and it also matches [ErrRedactionRefused]. The
	// [Writer] is left exactly as it was.
	ErrRedactionPixelCheck = errors.New("redaction refused: a rendering of the redacted page does not show what the regions promise")

	// ErrInvalidRedactOptions is returned by [Writer.Redact] when a
	// [RedactOption] is out of range: a [WithRedactionJPEGQuality] outside 1
	// to 100. The [Writer] is left as it was.
	ErrInvalidRedactOptions = errors.New("invalid redaction options")

	// ErrPageDeletionIncomplete is returned by [Writer.WriteTo] when
	// [Writer.DeletePages] could not walk one of the document's reference
	// structures to the bottom, because it nests deeper than that prune's depth
	// bound.
	//
	// Deleting a page means unhooking every reference that reaches it:
	//
	//   - the structure tree through /Pg;
	//   - the outline through /Dest and /A;
	//   - the named destination trees;
	//   - a field's /Kids through its widgets' /P.
	//
	// The rewrite copies whatever the catalog still reaches, so a reference
	// left behind keeps the deleted page and its content stream alive. Writing
	// that file would report one fewer page while still carrying the page's
	// bytes. That is worse than refusing for a caller deleting a page to remove
	// what is on it. Nothing is written.
	//
	// Real documents nest a few dozen levels in any of these structures, so
	// none of them reaches this.
	ErrPageDeletionIncomplete = errors.New("page deletion incomplete: a prune stopped at its depth bound, so the deleted page would survive in the output")

	// ErrAutoTagAlreadyTagged is what
	// [github.com/gotenberg/litho/pkg/models.AutoTagReport.Skipped] wraps when
	// [Writer.AutoTag] left the document alone because it already declares a
	// logical structure: a catalog /StructTreeRoot (ISO 32000-1, 14.7.2) or
	// /MarkInfo with /Marked true (ISO 32000-1, 14.7.1). A second tree would
	// replace the producer's. Like every skip, it is reported, not returned:
	// the output is written without a new tree.
	ErrAutoTagAlreadyTagged = tagging.ErrAlreadyTagged

	// ErrAutoTagMarkedContent is what
	// [github.com/gotenberg/litho/pkg/models.AutoTagReport.Skipped] wraps when
	// [Writer.AutoTag] left the document alone because a page's content
	// already holds a marked-content sequence, a BDC or BMC operator (ISO
	// 32000-1, 14.6), and marking it again would nest or cross it. That
	// includes the /Artifact sequence a stamp queued before AutoTag wraps its
	// content in. [github.com/gotenberg/litho/pkg/models.AutoTagReport.Page]
	// names the first such page.
	ErrAutoTagMarkedContent = tagging.ErrMarkedContent

	// ErrAutoTagUnreadableContent is what
	// [github.com/gotenberg/litho/pkg/models.AutoTagReport.Skipped] wraps when
	// [Writer.AutoTag] left the document alone because a page's content cannot
	// be assembled, so it cannot be shown to be unmarked.
	// [github.com/gotenberg/litho/pkg/models.AutoTagReport.Page] names the
	// first such page.
	ErrAutoTagUnreadableContent = tagging.ErrUnreadableContent

	// ErrAutoTagNothingToTag is what
	// [github.com/gotenberg/litho/pkg/models.AutoTagReport.Skipped] wraps when
	// [Writer.AutoTag] left the document alone because no page draws text or
	// an image it places in a structure element. Text drawn only inside form
	// XObjects counts as none: AutoTag does not descend into them. Running
	// headers and footers count as none beside such text, and as the document's
	// content when it shows nothing else.
	ErrAutoTagNothingToTag = tagging.ErrNothingToTag

	// ErrAutoTagTooManyElements is what
	// [github.com/gotenberg/litho/pkg/models.AutoTagReport.Skipped] wraps when
	// [Writer.AutoTag] left the document alone because it would take more than
	// 524,288 structure elements, which are 5,000 dense pages.
	ErrAutoTagTooManyElements = tagging.ErrTooManyElements

	// ErrAttachmentTreeIncomplete is returned by [Writer.WriteTo],
	// [Split] and [Merge] when the document's /EmbeddedFiles name tree nests
	// deeper than the attachment walk reads.
	//
	// Adding, removing, splitting and merging all rebuild that tree from what
	// the walk collected, so an entry below the bound would be absent from the
	// rebuilt tree: adding one attachment would destroy the others, and a split
	// or merge would carry none of them across. The same truncation makes
	// [Writer.RemoveAttachment] match nothing and report success having removed
	// nothing. Every outcome is silent data loss or a false success, so litho
	// refuses and writes nothing. Real trees nest two or three levels, so no
	// ordinary document reaches this.
	ErrAttachmentTreeIncomplete = errors.New("attachment tree incomplete: the embedded-files tree nests deeper than the attachment walk reads, so rebuilding it would drop entries")

	// ErrNameHoldsNull is returned, wrapped with the name, by
	// [Writer.WriteTo], [Split] and [Merge] when an object they write holds
	// a name with a NUL byte in it. ISO 32000-1, 7.3.5 excludes NUL from
	// every name, so no spelling of that name conforms. Only a "#00" escape
	// in the source produces one: writing it back repeats the fault, and
	// dropping the byte renames it, which can collide with a name the
	// document already uses or orphan a content stream that still spells it
	// the old way. litho refuses rather than write either. The destination
	// then holds an incomplete file, as it does after any write error.
	ErrNameHoldsNull = writer.ErrNameHoldsNull

	// ErrRemediationBrokePDF is returned by [Writer.RemediatePDFA] and
	// [Writer.RemediatePDFUA] when applied fixes make the output regress
	// beyond the configured
	// [github.com/gotenberg/litho/pkg/models.RegressionTolerance]. It applies
	// when rolling back content-modifying fixers did not recover the document.
	//
	// The source [Reader] is left untouched. The caller can retry with a looser
	// tolerance, disable aggressive fixes, or report the document as unfixable.
	ErrRemediationBrokePDF = errors.New("remediation broke the PDF beyond the configured regression tolerance")

	// ErrRemediationUnverified is returned, wrapping the file-system error,
	// by [Writer.RemediatePDFA] and the other remediation methods when the
	// remediation cannot create, write or close the temp file it reopens to
	// revalidate its output. Without that file litho can neither check the
	// output for regressions nor list what it leaves unrepaired, so the
	// remediation is undone rather than reported. Point the temp files at a
	// writable directory with [WithTempDir].
	ErrRemediationUnverified = errors.New("remediation output could not be written to a temp file to verify it")

	// ErrFontNotSupplied is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a font the
	// [github.com/gotenberg/litho/pkg/plugins.FontProvider] supplied no
	// program for.
	ErrFontNotSupplied = remediation.ErrFontNotSupplied

	// ErrFontProgramInvalid is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a supplied
	// program litho cannot read as a TrueType, OpenType or CFF font, or one
	// larger than the document's stream budget
	// ([github.com/gotenberg/litho/pkg/models.Limits]).
	ErrFontProgramInvalid = remediation.ErrFontProgramInvalid

	// ErrFontEmbeddingRestricted is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a supplied
	// program whose OS/2 fsType forbids embedding its outlines.
	ErrFontEmbeddingRestricted = remediation.ErrFontEmbeddingRestricted

	// ErrFontKind is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a font the
	// supplied program cannot serve: a TrueType font given CFF outlines, a
	// symbolic font whose codes name no glyphs, a multiple master font, or a
	// composite font whose CIDs name no characters, such as an Identity
	// ordering.
	ErrFontKind = remediation.ErrFontKind

	// ErrFontCoverage is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a supplied
	// program lacking a glyph for a code the document shows.
	ErrFontCoverage = remediation.ErrFontCoverage

	// ErrFontWidths is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a supplied
	// program whose advances disagree with the widths the font declares by
	// more than one unit, so text would move, or for a font that declares no
	// widths.
	ErrFontWidths = remediation.ErrFontWidths

	// ErrFontRejected is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a font that,
	// embedded, would fail a rule of the profile it did not fail before.
	ErrFontRejected = remediation.ErrFontRejected

	// ErrFontUnwritable is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a font
	// dictionary written inline in a resource dictionary that no object number
	// reaches, so no embedded font can be written in its place.
	ErrFontUnwritable = remediation.ErrFontUnwritable

	// ErrFontRolledBack is the reason of a
	// [github.com/gotenberg/litho/pkg/models.FontRefusal] for a font whose
	// embedding was discarded with the other content repairs of its round,
	// when the output failed the integrity checks.
	ErrFontRolledBack = remediation.ErrFontRolledBack

	// errFontFileTooLarge marks a font file [WithFontFiles] and
	// [WithSystemFonts] skip, one past [maxFontFileBytes] or
	// [maxFontCollectionBytes].
	errFontFileTooLarge = errors.New("font file too large")

	// errFontIndexBudget marks a read past [maxFontIndexBytes], which ends
	// the index of [WithFontFiles] or [WithSystemFonts] with the files it
	// read.
	errFontIndexBudget = errors.New("font index byte budget spent")

	// ErrEditAfterRemediation is returned, wrapped with the names of the
	// refused call and of the remediation, when a [Writer] is asked for an edit
	// after a remediation. The remediations are [Writer.RemediatePDFA],
	// [Writer.RemediatePDFUA], [Writer.RemediateWTPDF],
	// [Writer.RemediateFacturX] and [Writer.RepairFacturX]. A second
	// remediation counts as an edit.
	//
	// A remediation validates and repairs the document as edited when it runs.
	// Its [github.com/gotenberg/litho/pkg/models.RemediationReport] describes
	// the output only if nothing edits that document afterwards. After one, a
	// Writer accepts [Writer.Sign], [Writer.WriteTo] and [Writer.Close], and
	// refuses everything else. Queue the edit before the remediation.
	//
	// A refused call queues nothing. A method that has an error return hands
	// the refusal back at once. Every refusal, whatever the method, is also
	// recorded. [Writer.WriteTo] returns the first one and writes nothing.
	// [Pipeline.WriteTo] returns it too for a [Pipeline.Split] or
	// [Pipeline.Merge] stage that follows a remediation.
	ErrEditAfterRemediation = errors.New("edit after a remediation; queue it before the remediation")

	// ErrPDFAForbidsEncryption is returned, naming the clause, when the output
	// of a PDF/A remediation would be encrypted. Every part of ISO 19005 forbids
	// the Encrypt key in the trailer: ISO 19005-1, 6.1.3, ISO 19005-2, 6.1.3,
	// ISO 19005-3, 6.1.3 and ISO 19005-4, 6.1.3. [Writer.RemediatePDFA],
	// [Writer.RemediateFacturX] and [Writer.RepairFacturX], whose Factur-X
	// output is a PDF/A-3 file, return it when [Writer.Encrypt] was called
	// before them or [NewWriter] was given [WithEncryption], and
	// [Writer.WriteTo] and [Pipeline.WriteTo] return it when WithEncryption
	// asks to encrypt what such a remediation produced. Nothing is written.
	ErrPDFAForbidsEncryption = errors.New("PDF/A forbids encryption: the trailer shall not contain the Encrypt key")

	// ErrPDFA1ForbidsObjectStreams is returned, naming the clause, when the
	// output of a PDF/A-1 remediation would carry a cross-reference stream.
	// ISO 19005-1, 6.1.4 forbids cross-reference streams, and packing objects
	// into object streams requires one, since a cross-reference table cannot
	// name a compressed object (ISO 32000-1, 7.5.8). [Writer.RemediatePDFA] at
	// PDF/A-1a or PDF/A-1b returns it when [NewWriter] was given
	// [WithObjectStreams] or [WithXRefStream], and [Writer.WriteTo] and
	// [Pipeline.WriteTo] return it when either asks to write what such a
	// remediation produced. Nothing is written. [WithDedup],
	// [WithImageRecompression], [WithStreamCompression] and
	// [WithFontSubsetting] write neither construct and stay allowed.
	ErrPDFA1ForbidsObjectStreams = errors.New("PDF/A-1 forbids cross-reference streams, which object streams require")

	// ErrPDFUAForbidsBarringAccessibility is returned, naming the clause, when
	// the output of a PDF/UA-1 remediation would be encrypted with permissions
	// that clear bit 10 of the P key, the permission to extract content for
	// accessibility (ISO 32000-1, 7.6.3.2, Table 22). ISO 14289-1, 7.16
	// requires an encrypted conforming file to set it.
	// [Writer.RemediatePDFUA] returns it when [Writer.Encrypt] or the
	// [WithEncryption] given to [NewWriter] asked for such permissions before
	// it, and [Writer.WriteTo] and [Pipeline.WriteTo] return it when
	// [WithEncryption] asks for them after it. Nothing is written.
	ErrPDFUAForbidsBarringAccessibility = errors.New("PDF/UA-1 requires an encrypted file to permit content extraction for accessibility: bit 10 of the P key shall be set")

	// ErrIncompatibleProfiles is returned, naming both profiles, when
	// [WithPDFUA] pairs a PDF/A profile with a PDF/UA profile no file can
	// conform to together, because each requires another PDF version.
	// PDF/UA-1 requires a version from 1.0 to 1.7 (ISO 14289-1, 6.1), so it
	// pairs with PDF/A-1, PDF/A-2 and PDF/A-3, Factur-X among them. PDF/A-4
	// requires a 2.x version (ISO 19005-4, 6.1.2) and PDF/UA-2 version 2.0
	// (ISO 14289-2, 6.1), so they pair with each other. [Writer.RemediatePDFA],
	// [Writer.RemediateFacturX] and [Writer.RepairFacturX] return it before
	// reading the document, and the Writer is left as it was.
	ErrIncompatibleProfiles = errors.New("the PDF/A and PDF/UA profiles require different PDF versions")

	// ErrEmptyInvoiceXML is returned by [Writer.RemediateFacturX] when
	// [github.com/gotenberg/litho/pkg/models.FacturXConfig.InvoiceXML] is nil
	// or zero-length. Factur-X requires an embedded Cross-Industry Invoice
	// payload.
	ErrEmptyInvoiceXML = errors.New("factur-x invoice XML is empty")

	// ErrNoInvoiceAttachment is returned by [Writer.RepairFacturX] when
	// the document embeds no attachment named after a known hybrid
	// invoice convention (factur-x.xml, zugferd-invoice.xml,
	// ZUGFeRD-invoice.xml).
	ErrNoInvoiceAttachment = errors.New("no hybrid invoice attachment found")

	// ErrInvalidFacturXLevel is returned by [Writer.RemediateFacturX] when
	// [github.com/gotenberg/litho/pkg/models.FacturXConfig.Level] does not
	// match one of the documented [models.FacturXLevel] constants.
	ErrInvalidFacturXLevel = errors.New("factur-x conformance level is invalid")

	// ErrInvoiceNotCII is returned, wrapped with the reason, by
	// [Writer.RemediateFacturX] when
	// [github.com/gotenberg/litho/pkg/models.FacturXConfig.InvoiceXML] is not
	// well-formed XML whose root is CrossIndustryInvoice in the UN/CEFACT
	// CrossIndustryInvoice:100 namespace, the syntax Factur-X 1.0.07 embeds
	// (EN 16931-3-3). The Writer is left as it was.
	ErrInvoiceNotCII = compliance.ErrInvoiceNotCII

	// ErrFacturXLevelMismatch is returned, wrapped, by
	// [Writer.RemediateFacturX] when
	// [github.com/gotenberg/litho/pkg/models.FacturXConfig.Level] is not the
	// level the invoice XML declares in its specification identifier (BT-24),
	// which Factur-X 1.0.07, 4.3 fixes per level and the validator judges the
	// XML against. The message names both levels and the identifier. The
	// Writer is left as it was.
	ErrFacturXLevelMismatch = errors.New("factur-x conformance level does not match the invoice XML")

	// ErrInvalidFacturXProfile is returned by [Writer.RemediateFacturX] when
	// [github.com/gotenberg/litho/pkg/models.FacturXConfig.Profile] is not a
	// PDF/A-3 conformance level. Factur-X 1.0.07 mandates a PDF/A-3 archival
	// base.
	ErrInvalidFacturXProfile = errors.New("factur-x requires a PDF/A-3 profile")

	// ErrInvalidZUGFeRDVersion is returned by [Reader.ValidateZUGFeRD]
	// when the version argument does not match one of the documented
	// [models.ZUGFeRDVersion] constants.
	ErrInvalidZUGFeRDVersion = errors.New("zugferd version is invalid")

	// ErrInvalidCMYKProfile is returned by [Open] and [OpenFile] when the
	// profile given to [WithDefaultCMYKProfile] is not a CMYK ICC profile
	// litho can convert colours through.
	ErrInvalidCMYKProfile = errors.New("invalid default CMYK profile")

	// ErrInvalidColorTarget is returned by [Writer.ConvertColors] when the
	// profile [ICCColorTarget] names, or the one the document's output intent
	// carries, is not an ICC profile of a grey, RGB or CMYK data colour space
	// litho can convert colours to, or when a [ColorOption] is out of
	// range: a rendering intent no constant names, a [WithJPEGQuality]
	// outside 1 to 100. The [Writer] is left as it was.
	ErrInvalidColorTarget = errors.New("invalid colour conversion target")

	// ErrNoOutputIntent is returned by [Writer.ConvertColors] for the
	// [OutputIntentColorTarget] of a document whose catalog states no output
	// intent with a destination profile (ISO 32000-1, 14.11.5). Name the
	// target instead, such as [CMYKColorTarget]. The [Writer] is left as it
	// was.
	ErrNoOutputIntent = errors.New("document states no output intent with a destination profile")

	// ErrColorConversionRefused is returned by [Writer.ConvertColors] when a
	// colour the document paints cannot be converted to the target: a colour
	// space it cannot read, an image it cannot decode or re-encode, or a
	// construct the conversion does not rewrite. Converting part of a document
	// leaves colours in two spaces where the caller asked for one, so the
	// conversion refuses and names the construct. The [Writer] is left as it
	// was.
	ErrColorConversionRefused = errors.New("colour conversion refused: the document paints a colour that cannot be converted")

	// ErrOutputIntentConflict is returned by [Writer.ConvertColors] for a
	// CMYK target, [CMYKColorTarget] or an [ICCColorTarget] over a CMYK
	// profile, when the document keeps an output intent of another subtype
	// than GTS_PDFA1, a GTS_PDFX intent among them, whose destination profile
	// is another CMYK profile: viewers read DeviceCMYK through that intent
	// (ISO 32000-1, 14.11.5), so the converted colours would print as another
	// device's. The error names the intent's /OutputConditionIdentifier.
	// [WithReplacedOutputIntents] points such intents at the target profile
	// instead. It is a sentinel of its own, not an [ErrColorConversionRefused]:
	// every colour converts, the document's printing condition is what
	// disagrees. The [Writer] is left as it was.
	ErrOutputIntentConflict = errors.New("an output intent the conversion keeps names another CMYK profile than the target's")

	// ErrInvalidBookmarkOptions is returned, wrapped, when a
	// [BookmarkGenerationOptions] field is out of range: a negative MaxDepth
	// or MaxTitleLength, a MinFontSizeRatio that is negative or not finite,
	// or a HeadingScoreThreshold outside 0 to 1. [Reader.GenerateBookmarks]
	// returns it at once. [Writer.WriteTo] returns it for
	// [Writer.GenerateBookmarks] and writes nothing, and [Split] and [Merge]
	// return it for the Generation of [WithBookmarks] before reading a page.
	ErrInvalidBookmarkOptions = errors.New("invalid bookmark generation options")

	// ErrInvalidFlattenOptions is returned by [Writer.FlattenTransparency]
	// when a [FlattenOption] is out of range: a [WithFlattenDPI] that is not
	// a positive finite number. The [Writer] is left as it was.
	ErrInvalidFlattenOptions = errors.New("invalid transparency flattening options")

	// ErrTransparencyFlatteningRefused is returned by
	// [Writer.FlattenTransparency] when the document's page tree does not
	// read, or a page cannot be flattened: its
	// regions do not settle within the passes litho allows them, its
	// transparency does not fit the render pixel budget even at screen
	// resolution, or it cannot be written back. The error names the page.
	// The [Writer] is left as it was. A page whose content does not read is
	// no refusal: it is left as it is and listed in
	// [github.com/gotenberg/litho/pkg/models.FlattenReport.SkippedPages].
	ErrTransparencyFlatteningRefused = errors.New("transparency flattening refused")

	// ErrInvalidLimits is returned, wrapped in an error naming the field, by
	// [ValidateLimits], by [Open] and [OpenFile] when a budget given to
	// [WithLimits] is negative or above its ceiling, and by a [Conversion] for
	// one given to [WithConvertLimits]. See
	// [github.com/gotenberg/litho/pkg/models.Limits].
	ErrInvalidLimits = limits.ErrInvalid

	// ErrInvalidConvertOptions is returned, wrapped in an error naming the
	// option, by a [Conversion] when an option is out of range or two
	// options exclude each other: a paper side outside 3 to 14,400 points,
	// margins that leave no room on the page (also
	// [ErrConvertMarginsTooLarge]), a scale outside [0.1, 2], a media type
	// other than print and screen, a base URL that is not absolute, a version
	// a conversion does not write, a Markdown template that never calls
	// toHTML, a sheet the workbook does not have, a single page asked with a
	// page range.
	ErrInvalidConvertOptions = typeset.ErrInvalidOptions

	// ErrConvertMarginsTooLarge is returned, wrapped in an error naming the
	// margins and the page, by a [Conversion] whose [WithMargins], or one of
	// its one-sided forms, leaves no room for the content on the paper or on a
	// page of the source. It wraps [ErrInvalidConvertOptions].
	ErrConvertMarginsTooLarge = typeset.ErrMarginsTooLarge

	// ErrConversionReused is returned, wrapped, when a [Conversion] runs a
	// second time: it reads its source once. Make a new one from a new
	// reader of the source.
	ErrConversionReused = errors.New("conversion already ran")

	// ErrConvertInputTooLarge is returned, wrapped, by a [Conversion] for a
	// source longer than
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxConvertInputBytes], for
	// a document whose elements, cascade, boxes, parts or cells pass the
	// converter's caps, and for one the
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxConvertMemoryBytes]
	// budget cannot hold, in every format. Nothing is written. A refusal by
	// the budget also wraps [ErrConvertMemoryBudget], and one by
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxConvertOutputBytes]
	// [ErrConvertOutputTooLarge]; a cap names itself in the message, and no
	// budget lets it through (see Refusals and caps in [Conversion]).
	ErrConvertInputTooLarge = limits.ErrInputTooLarge

	// ErrConvertMemoryBudget is returned, wrapped in an error naming what
	// was being held, by a [Conversion] whose source would make it hold more
	// than
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxConvertMemoryBytes],
	// in every format. Nothing is written. It wraps
	// [ErrConvertInputTooLarge], so a caller that checks for that error
	// finds a budget refusal too; a larger budget converts the document,
	// which no other refusal allows.
	ErrConvertMemoryBudget = limits.ErrMemoryBudget

	// ErrConvertOutputTooLarge is returned, wrapped in an error naming what
	// was being written, by a [Conversion] whose file would pass
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxConvertOutputBytes],
	// in every format. The file is never truncated: the conversion stops
	// before it writes another page, and the destination holds nothing or,
	// when the bound is passed as the file is copied to it, a part of the
	// file. It wraps [ErrConvertInputTooLarge], so a caller that checks for
	// that error finds an output refusal too; a larger bound converts the
	// document.
	ErrConvertOutputTooLarge = limits.ErrOutputTooLarge

	// ErrConvertTooManyPages is returned, wrapped, by a [Conversion] when the
	// layout needs more than
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxConvertPages] pages.
	// Nothing is written.
	ErrConvertTooManyPages = limits.ErrTooManyPages

	// ErrConvertMalformed is returned, wrapped, by a [Conversion] for a
	// DOCX, ODT, XLSX, ODS, PPTX or ODP source that is not a document of
	// its format, or whose required parts are missing or unreadable, for
	// an image source of no format [FromImage] reads or whose bytes do
	// not read as its format, and for an empty CSV file.
	ErrConvertMalformed = office.ErrMalformed

	// ErrConvertEncrypted is returned, wrapped, by a [Conversion] for an
	// encrypted DOCX, ODT, XLSX, ODS, PPTX or ODP source that
	// [WithOfficePassword] does not open: no password, a wrong one, or a
	// scheme litho does not read.
	ErrConvertEncrypted = office.ErrEncrypted

	// ErrConvertNoFonts is returned, wrapped, by a [Conversion] when the
	// font directories it reads hold no usable font, a directory that does
	// not exist among them. It names the host's fonts, not the input:
	// [IsInvalidInput] does not report it. Nothing is written.
	ErrConvertNoFonts = text.ErrNoFonts

	// ErrConvertResourceUnavailable is returned, wrapped in an error naming
	// the resource and why it did not load, by a [Conversion] of an HTML
	// or Markdown source under [WithRequiredResources] when a stylesheet,
	// an @import, a picture or a font the source names does not load, and
	// by one of a Markdown source, under any option, when a Markdown file
	// its template names does not load ([WithMarkdownTemplate]).
	// [IsInvalidInput] reports it: the source names a resource the
	// caller's resources and client do not deliver. Nothing is written.
	ErrConvertResourceUnavailable = htmlconv.ErrResourceUnavailable

	// ErrStreamTooLarge is returned, wrapped, when decoding a stream would
	// produce more than
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxStreamBytes] bytes: by
	// [Reader.DecodeImage] and an image's Decode function alongside
	// [ErrImageNotDecodable], by [Writer.ConvertColors] alongside
	// [ErrColorConversionRefused], and by the Open function of an image or an
	// embedded file.
	ErrStreamTooLarge = filter.ErrDecompressionBomb

	// ErrDamagedStream is returned, wrapped in an error naming the filter and
	// the defect, by a [Reader] opened with [WithStrictStreams] where it
	// decodes a stream whose data litho would otherwise salvage: data damaged
	// after some of it decoded, or data that breaks a rule of its format and
	// decodes whole all the same, such as a zlib checksum missing or wrong.
	// [Reader.SalvagedStreams] lists those streams without refusing them.
	// The Open function of an image or an embedded file returns it, wrapped
	// alongside the decoder's error, for a stream whose data does not decode
	// at all, whatever the Reader's options.
	ErrDamagedStream = filter.ErrSalvagedStream

	// ErrPageContentTooLarge is returned, wrapped, when the decoded content of
	// a page, summed across the streams of its /Contents array, takes more
	// than a quarter of
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxStreamBytes]: by
	// [Reader.ExtractText] and the other calls that read a page's operators,
	// and by [Writer.Redact] alongside [ErrRedactionRefused]. Validation and
	// remediation read such a page as they read a damaged one instead.
	// [Writer.WriteTo] for a [Writer.StampPDF], and [Compose], return it for
	// a source page whose content takes more than the whole of MaxStreamBytes:
	// they draw the page as one stream and parse none of its operators.
	ErrPageContentTooLarge = limits.ErrPageContentTooLarge

	// ErrObjectTooLarge is returned, wrapped, when the parse of one object
	// would hold more than a quarter of
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxStreamBytes], and
	// never less than 16 MiB, in memory: by the calls that need that object,
	// such as [Reader.PageCount] and every call that needs the pages when it
	// is the root of the page tree. A page, a field, an annotation, a font
	// or an outline item past it is skipped as a damaged one is, and the call
	// succeeds without it. The same error wraps [ErrMalformedPDF] too, so a
	// caller that only tests for a damaged file reads it as one. A Reader
	// opened with a larger MaxStreamBytes reads the object.
	ErrObjectTooLarge = document.ErrObjectTooLarge

	// ErrImageTooLarge is returned, wrapped alongside [ErrImageNotDecodable],
	// by [Reader.DecodeImage] and an image's Decode function when the image,
	// or the JPEG, JPEG 2000 or JBIG2 data it holds, declares more than
	// [github.com/gotenberg/litho/pkg/models.Limits.MaxImagePixels] allows, or
	// its decoded samples take more than four bytes a pixel of that budget; by
	// an image's Open function when that data does; wrapped alongside
	// [ErrColorConversionRefused], by [Writer.ConvertColors] for an image it
	// cannot convert within that budget;
	// and, wrapped alongside [ErrInvalidImage], by [Writer.WriteTo] for a PNG
	// given to [Writer.StampImage] whose header states more pixels than that
	// cap. A conversion under [WithStrictLimits] returns it, wrapped
	// alongside [ErrConvertInputTooLarge], for a picture past the cap.
	ErrImageTooLarge = pdfimage.ErrImageTooLarge

	// ErrSchematronRuleSkipped is returned by [Reader.ValidateFacturX]
	// and [Reader.ValidateZUGFeRD] as an advisory entry in the
	// violations slice whenever a Schematron rule's XPath could not
	// be compiled or evaluated by the bundled engine. The rule's
	// verdict is unknown; the document neither passes nor fails it.
	//
	// Use [errors.Is] to separate advisories from real violations:
	//
	//	for _, e := range errs {
	//	    if errors.Is(e, pdf.ErrSchematronRuleSkipped) { continue }
	//	    // real violation
	//	}
	//
	// The wrapped error's string identifies the rule id and the
	// XPath construct that triggered the skip (typically an
	// XPath 2.0 function the engine does not implement, e.g.
	// "tokenize", "for $x in ... return", "string-to-codepoints").
	ErrSchematronRuleSkipped = compliance.ErrSchematronRuleSkipped

	// ErrNoMetadata is returned by [Reader.Metadata] when the document
	// carries neither an /Info dictionary nor an XMP packet. Absence is
	// not a failure for most callers: match it with [errors.Is] to tell
	// "no metadata" from a genuine extraction error.
	ErrNoMetadata = semantics.ErrNoMetadata
)

// Pipeline sentinel errors surface structural problems with a [Pipeline]
// declaration. Each is wrapped in a [PipelineStageError] so callers can
// match on the sentinel via [errors.Is] while still inspecting the
// offending stage via [errors.As].
//
// Sign combined with encryption or decryption is enforced by
// [Writer.WriteTo] at execution time and surfaces as
// [ErrSignFullRewriteIncompatible], a regular error from
// [Pipeline.WriteTo], not a pipeline sentinel.
var (
	// ErrPipelineEmpty indicates a pipeline has no source stage.
	ErrPipelineEmpty = errors.New("pipeline has no source")

	// ErrPipelineNoSource indicates a stage was declared before the stage
	// that seeds the pipeline, [Pipeline.Open], [Pipeline.Compose],
	// [Pipeline.Convert] or [Pipeline.MergePipelines], or one of the first
	// three after another stage.
	ErrPipelineNoSource = errors.New("pipeline stage requires a loaded source")

	// ErrPipelineNothingToMerge indicates [Pipeline.Merge] was called
	// with an empty slice of other sources.
	ErrPipelineNothingToMerge = errors.New("merge requires at least one other source")

	// ErrPipelineEmptyPageList indicates [Pipeline.Split] was called
	// with an empty page list.
	ErrPipelineEmptyPageList = errors.New("split requires at least one page")

	// ErrPipelineNoPipelines indicates [Pipeline.MergePipelines] was called
	// with no pipeline, or with a nil one.
	ErrPipelineNoPipelines = errors.New("merging pipelines requires at least one pipeline")

	// ErrPipelineNested indicates a pipeline given to
	// [Pipeline.MergePipelines] calls MergePipelines itself.
	ErrPipelineNested = errors.New("a merged pipeline cannot merge pipelines")

	// ErrPipelineShared indicates a pipeline given to
	// [Pipeline.MergePipelines] twice, or the pipeline that merges it.
	ErrPipelineShared = errors.New("a pipeline is merged once")

	// ErrPipelineConversionShared indicates a [Conversion] given to
	// [Pipeline.Convert] twice: by a pipeline and a pipeline it merges, or
	// by two pipelines [Pipeline.MergePipelines] merges. A Conversion reads
	// its source once. The pipeline refuses it before any stage runs.
	ErrPipelineConversionShared = errors.New("a conversion runs in one pipeline")

	// ErrInvalidPipelineConcurrency is returned by [Pipeline.WriteTo] when
	// [WithPipelineConcurrency] is given a number outside [1, 64].
	ErrInvalidPipelineConcurrency = errors.New("invalid pipeline concurrency")
)

// PipelineStageError locates a validation or execution failure to a specific
// pipeline stage. Use [errors.As] to extract it; the wrapped Err matches one
// of the pipeline sentinel errors for structural problems, or an execution
// error for runtime failures.
//
// The stage is where the failure surfaced, which for an edit is not always
// the stage that queued it: an edit applies when a later stage writes the
// document, a Split, a Merge, a remediation or the final write. Err then
// holds the edit's [EditError], whose Label names the Apply stage that queued
// it.
// Concurrent reads of a value are safe; a write needs synchronization.
type PipelineStageError struct {
	// Index is the 0-based position of the stage in declaration order.
	Index int
	// Name is the short stage identifier, e.g. "split", "remediate-pdfa".
	Name string
	// Label is the label [WithEditLabel] gave the stage, "" for an unlabeled
	// Apply stage and for every other stage.
	Label string
	// Err is the underlying error.
	Err error
}

// Error implements the error interface.
func (e *PipelineStageError) Error() string {
	if e == nil || e.Err == nil {
		return "pipeline stage error"
	}
	if e.Label != "" {
		return fmt.Sprintf("pipeline stage %d (%s %q): %s", e.Index, e.Name, e.Label, e.Err.Error())
	}
	return fmt.Sprintf("pipeline stage %d (%s): %s", e.Index, e.Name, e.Err.Error())
}

// Unwrap returns the wrapped error so callers can use [errors.Is].
func (e *PipelineStageError) Unwrap() error { return e.Err }

// EditError reports an edit queued on a [Writer] that failed when litho
// applied it. Use [errors.As] to extract it.
//
// A Writer applies the edits it queues later than they are queued: during
// [Writer.WriteTo], or during a [Writer.Redact], [Writer.ConvertColors],
// [Writer.FlattenTransparency] or remediation that reads the document as the
// edits before it leave it. The error of such a call, when an edit fails,
// holds the EditError of the call that queued the edit. A signature or a
// document timestamp that fails is reported the same way, under the method
// that asked for it.
//
// [Writer.WriteTo] also returns one for the first call a remediated Writer
// refused (see [ErrEditAfterRemediation]).
//
// Err matches what the method documents under [errors.Is], so
// [IsInvalidInput] classifies an EditError as it classifies Err.
// Concurrent reads of a value are safe; a write needs synchronization.
type EditError struct {
	// Label is the label in effect when the edit was queued, set by
	// [Writer.SetEditLabel] or by the [WithEditLabel] of the [Pipeline.Apply]
	// stage that queued it. It is "" for an unlabeled edit.
	Label string
	// Method names the [Writer] method that queued the edit, such as
	// "StampPDF", "Sign" or "Timestamp".
	Method string
	// Err is the underlying error.
	Err error
}

// Error implements the error interface.
func (e *EditError) Error() string {
	if e == nil || e.Err == nil {
		return "edit failed"
	}
	if e.Label != "" {
		return fmt.Sprintf("edit %q, Writer.%s: %s", e.Label, e.Method, e.Err.Error())
	}
	return fmt.Sprintf("Writer.%s: %s", e.Method, e.Err.Error())
}

// Unwrap returns the wrapped error so callers can use [errors.Is].
func (e *EditError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// invalidInputErrors lists the sentinels the caller causes: a document litho
// cannot read or edit as asked, or an argument out of range. See
// [IsInvalidInput]. TestEverySentinelIsClassified fails when a sentinel is
// neither in it nor in the test's list of the other sentinels.
var invalidInputErrors = []error{
	ErrInvalidPassword,
	ErrNotAPDF,
	ErrMalformedPDF,
	ErrDamagedXRef,
	ErrUnsupportedEncryption,
	ErrFontMissing,
	ErrRequiresOCR,
	ErrImageNotFound,
	ErrImageNotDecodable,
	ErrRenderTooLarge,
	ErrInvalidRenderOptions,
	ErrFormFieldNotFound,
	ErrFormTooLarge,
	ErrFormFieldValue,
	ErrInvalidPageNumber,
	ErrInvalidPageRange,
	ErrInvalidRotation,
	ErrEmptyPageList,
	ErrPageCountMismatch,
	ErrEmptyText,
	ErrEmptyData,
	ErrUnsupportedMimeType,
	ErrInvalidFont,
	ErrInvalidImage,
	ErrTextNotEncodable,
	ErrNoFontCovers,
	ErrFlattenIncomplete,
	ErrNoPageLeft,
	ErrSourceIndexOutOfRange,
	ErrInvalidPageSize,
	ErrInvalidPlacement,
	ErrInvalidStampPosition,
	ErrSignFullRewriteIncompatible,
	ErrSignaturesDropped,
	ErrEncryptionDropped,
	ErrSignatureFieldUnavailable,
	ErrSignatureFieldLocked,
	ErrSeedValueUnmet,
	ErrSignatureNotPAdES,
	ErrCertificateRevoked,
	ErrSignerKeyUnsupported,
	ErrSignerKeyMismatch,
	ErrSignerCertificateUsage,
	ErrSignerKeyEncrypted,
	ErrSignerPEM,
	ErrSignerPKCS12,
	ErrSignerPKCS12Password,
	ErrEncryptedNotAuthenticated,
	ErrPasswordRejected,
	ErrRedactionRefused,
	ErrRedactionIncomplete,
	ErrRedactionPixelCheck,
	ErrInvalidRedactOptions,
	ErrPageDeletionIncomplete,
	ErrAutoTagAlreadyTagged,
	ErrAutoTagMarkedContent,
	ErrAutoTagUnreadableContent,
	ErrAutoTagNothingToTag,
	ErrAutoTagTooManyElements,
	ErrAttachmentTreeIncomplete,
	ErrNameHoldsNull,
	ErrRemediationBrokePDF,
	ErrRemediationUnverified,
	ErrFontNotSupplied,
	ErrFontProgramInvalid,
	ErrFontEmbeddingRestricted,
	ErrFontKind,
	ErrFontCoverage,
	ErrFontWidths,
	ErrFontRejected,
	ErrFontUnwritable,
	ErrFontRolledBack,
	ErrEditAfterRemediation,
	ErrPDFAForbidsEncryption,
	ErrPDFA1ForbidsObjectStreams,
	ErrPDFUAForbidsBarringAccessibility,
	ErrIncompatibleProfiles,
	ErrEmptyInvoiceXML,
	ErrNoInvoiceAttachment,
	ErrInvalidFacturXLevel,
	ErrInvoiceNotCII,
	ErrFacturXLevelMismatch,
	ErrInvalidFacturXProfile,
	ErrInvalidZUGFeRDVersion,
	ErrInvalidCMYKProfile,
	ErrInvalidColorTarget,
	ErrNoOutputIntent,
	ErrColorConversionRefused,
	ErrOutputIntentConflict,
	ErrInvalidBookmarkOptions,
	ErrInvalidFlattenOptions,
	ErrTransparencyFlatteningRefused,
	ErrInvalidLimits,
	ErrInvalidConvertOptions,
	ErrConvertMarginsTooLarge,
	ErrConvertInputTooLarge,
	ErrConvertMemoryBudget,
	ErrConvertOutputTooLarge,
	ErrConvertTooManyPages,
	ErrConvertMalformed,
	ErrConvertEncrypted,
	ErrConvertResourceUnavailable,
	ErrStreamTooLarge,
	ErrDamagedStream,
	ErrPageContentTooLarge,
	ErrObjectTooLarge,
	ErrImageTooLarge,
	ErrPipelineNothingToMerge,
	ErrPipelineEmptyPageList,
	ErrPipelineNoPipelines,
}

// IsInvalidInput reports whether err comes from the caller's input: a
// document litho cannot read or edit as asked, or an argument out of range.
// A service answers such an error as a client error, and any other as a
// server error.
func IsInvalidInput(err error) bool {
	for _, target := range invalidInputErrors {
		if errors.Is(err, target) {
			return true
		}
	}

	return false
}
