// Package annot decides which annotation appearances a viewer draws on a page,
// and where (ISO 32000-1, 12.5.5).
//
// [Collect] walks a page's /Annots array in order and returns one
// [Appearance] per annotation a viewer paints: the normal appearance stream
// (/AP /N, or the entry of its subdictionary that /AS selects), the resources
// it runs with, and the matrix of Algorithm 8.1 that places its /BBox on the
// annotation's /Rect. Annotations it leaves out come back as a [Skip] with a
// [Reason]. The package paints nothing: the renderer runs each appearance as
// a form XObject.
//
// An annotation with no appearance stream is skipped, unless
// [Options.Synthesize] asks for one: [Collect] then builds, for drawing only,
// what ISO 32000-1 defines from the dictionary for Square, Circle, Line,
// Polygon, PolyLine, Ink, the text markup types, a Link's border, the frame of
// a FreeText that holds no text and the /MK box of a widget whose field shows
// nothing else, as viewers do (see [Appearance.Synthesized]), and litho's own
// drawing of the predefined icon a Text or FileAttachment annotation's /Name
// names (12.5.6.4, Table 172; 12.5.6.15, Table 187), where each viewer draws
// its own. A FreeText holding text, a Stamp, a Sound, a Popup and a widget
// showing a value, a mark or a caption need a viewer's icons or fonts and stay
// skipped. Writing an appearance into the file is a remediation matter (see
// the appearance fixers of package remediation).
//
// Optional content (/OC) and the /NoRotate and /NoZoom flags are reported, not
// applied: the caller knows the optional-content configuration and the page's
// device transform.
//
// [Collect] holds no state between calls and is safe for concurrent use with
// distinct or shared documents, as far as [document.Document] reads are.
package annot
