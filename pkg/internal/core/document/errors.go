package document

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/panicerr"
)

// Sentinel errors for distinct document-level failure states.
var (
	// ErrMissingHeader indicates the file does not begin with a %PDF- header.
	ErrMissingHeader = errors.New("not a valid PDF document (missing %PDF- header)")

	// ErrMalformedPDF indicates a document whose structure litho cannot read
	// past: no catalog to reach from the trailer (ISO 32000-1, 7.5.5 and
	// 7.7.2), or no page tree to reach from the catalog (7.7.3), after every
	// recovery litho attempts. A file cut short reads this way once the
	// objects it lost are the ones the structure starts from. pkg/pdf
	// re-exports it as pdf.ErrMalformedPDF.
	ErrMalformedPDF = parser.ErrMalformedPDF

	// ErrObjectTooLarge indicates an object whose parse would hold more than
	// [limits.MaxObjectBytes]: resolving it fails with an error that wraps
	// both it and ErrMalformedPDF. pkg/pdf re-exports it as
	// pdf.ErrObjectTooLarge.
	ErrObjectTooLarge = parser.ErrObjectTooLarge

	// ErrDamagedXRef indicates the cross-reference table could not be located or parsed.
	ErrDamagedXRef = errors.New("damaged or missing cross-reference table")

	// ErrCircularRef indicates an indirect reference chain loops back on itself.
	ErrCircularRef = errors.New("circular reference detected")

	// ErrObjectNotFound indicates an object number referenced in the xref has no entry.
	ErrObjectNotFound = errors.New("object not found in xref")

	// ErrNoRevision indicates the bytes before an offset do not end in a
	// revision that can be read: no cross-reference section and trailer end
	// them (ISO 32000-1, 7.5.6).
	ErrNoRevision = errors.New("no revision ends at this offset")

	// ErrInternalPanic is the sentinel a recovered panic wraps. The public API
	// boundary returns it, and so does a worker goroutine that recovers its own
	// panic, since the boundary's recover runs on the calling goroutine and
	// never sees one raised on another. pkg/pdf re-exports it as
	// pdf.ErrInternalPanic. It is [panicerr.ErrInternalPanic], which the
	// codecs below the document wrap from their own workers.
	ErrInternalPanic = panicerr.ErrInternalPanic
)

// Sentinel classes of the raw-byte format violations the document's checks
// report. Each violation reads its own message and matches its class under
// [errors.Is].
var (
	// ErrObjectHeaderFormat marks a format violation in the white space and
	// EOL markers around an indirect object's header or its endobj keyword
	// (ISO 32000-1, 7.3.10; ISO 19005-2, 6.1.9 t1).
	ErrObjectHeaderFormat = errors.New("object header format violation")

	// ErrXRefFormat is the class of the cross-reference table format
	// violations: [ErrXRefEOLMarkers] and [ErrXRefSubsectionSpacing] each
	// match it under [errors.Is]. ISO 32000-1, 7.5.4 states the table syntax
	// they check.
	ErrXRefFormat = errors.New("cross-reference table format violation")

	// ErrXRefEOLMarkers marks a cross-reference table whose xref keyword is
	// not followed by a single EOL marker and then the subsection header, the
	// requirement ISO 19005-1, 6.1.4 t2 and ISO 19005-2, 6.1.4 t2 state. Any
	// byte but a digit after the marker breaks it, white space included, and so
	// does a table with no subsection header at all.
	ErrXRefEOLMarkers = fmt.Errorf("%w: EOL markers after the xref keyword", ErrXRefFormat)

	// ErrXRefSubsectionSpacing marks a cross-reference table whose subsection
	// header is not the two numbers separated by a single space. ISO 19005-1,
	// 6.1.4 t1 states the requirement, and later parts dropped it.
	ErrXRefSubsectionSpacing = fmt.Errorf("%w: subsection header spacing", ErrXRefFormat)
)

// Why [ResolvePagesPruned] lists a page tree kid, each a reason of
// [prunedKidReasons].
var (
	// errKidNotADictionary marks a page tree kid that resolves to no
	// dictionary: ISO 32000-1, 7.7.3 makes every node of the page tree one.
	errKidNotADictionary = fmt.Errorf("%w: page tree kid is not a dictionary", ErrMalformedPDF)

	// errPageTreeTooDeep marks a kid past [maxPageTreeDepth].
	errPageTreeTooDeep = fmt.Errorf("page tree nested deeper than %d levels", maxPageTreeDepth)

	// errPageTreeCycle marks a kid that is its own ancestor: ISO 32000-1,
	// 7.7.3.2 makes the page tree a strict tree.
	errPageTreeCycle = errors.New("page tree kid is its own ancestor")

	// errNotAPageTreeNode marks a kid that is neither a page nor a node of
	// pages with a /Kids entry (ISO 32000-1, 7.7.3.2, Table 29 and 7.7.3.3,
	// Table 30).
	errNotAPageTreeNode = errors.New("page tree kid is neither a page nor a node of pages")

	// errKidsDoNotRead marks a node of pages whose /Kids is no array of
	// kids (ISO 32000-1, 7.7.3.2, Table 29).
	errKidsDoNotRead = errors.New("page tree node's /Kids does not read")
)
