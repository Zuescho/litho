package odf

import "strings"

// LinkTarget returns the target of a link of the document, the xlink:href of
// a text:a, a draw:a or a click action, relative to the folder of the document,
// as the PDF beside it needs it.
//
// A relative IRI in a package starts from inside the package, as if the
// document were a folder (ODF 1.3, Part 2, 3.7): its first "../" leaves the
// package, so "../other.docx" is the file beside the document. That one goes;
// the next ones climb from the folder of the document. A flat document is no
// package, and its IRIs start from its folder already.
//
// Any other link stays as written: a URL, a "#name", and a relative IRI that
// does not leave the package. By 3.7 the latter names an entry of the package,
// which no PDF reader opens. LibreOffice writes a shape's link to the file
// beside a presentation that way.
//
// It is not for the paths of pictures and objects, which are entries of the
// package.
//
// # Corpus evidence
//
//   - probe, odt, ods and odp: LibreOffice 26.8.3.1 saves the links
//     "other.docx" and "../up.docx" of a flat document as "../other.docx" and
//     "../../up.docx", and exports both files to a PDF that links
//     "other.docx" and "../up.docx". It exports "../a:b.docx" as
//     "./a:b.docx".
//   - probe, odp: it saves a draw:a to "shape-a.docx" as "shape-a.docx", and
//     exports the draw:a "../shape-a.docx" of a package as it is written, one
//     folder above what 3.7 says.
//   - libreoffice/ods: sc/fdo79305.ods links "../../xlsx/databar.xlsx", a
//     file of the folder beside its own.
func (p *Package) LinkTarget(href string) string {
	if p.Flat {
		return href
	}
	rest := href
	for strings.HasPrefix(rest, "./") {
		rest = rest[len("./"):]
	}
	rest, ok := strings.CutPrefix(rest, "..")
	if !ok {
		return href
	}
	if rest == "" || rest[0] == '?' || rest[0] == '#' {
		return "." + rest
	}
	rest, ok = strings.CutPrefix(rest, "/")
	if !ok {
		return href
	}
	// An empty first segment, or one with a colon, would read as another kind
	// of reference without the "./" (RFC 3986, 4.2).
	segment := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		segment = rest[:i]
	}
	if segment == "" || strings.Contains(segment, ":") {
		return "./" + rest
	}
	return rest
}
