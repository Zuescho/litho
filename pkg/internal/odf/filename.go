package odf

import "github.com/gotenberg/litho/pkg/internal/convert/office"

// FileName returns what the text:file-name field el (ODF 1.3 Part 3, 7.3.6)
// of a text document or a presentation shows for the file name name: name, or
// name without its extension, as text:display asks. It returns false, for the
// content the document stores, without a name, for a field text:fixed holds,
// and for one that shows the folder ("full", the default, and "path"): the
// path stored is one of the machine the document comes from.
//
// # Corpus evidence
//
//   - probe, odt and odp: LibreOffice 26.8.3.1 prints, for a document
//     opened as "Report v2.fodt", the display name-and-extension as "Report
//     v2.fodt" and name as "Report v2".
func FileName(el *Element, name string) (string, bool) {
	if name == "" || el.A(NSText, "fixed") == "true" {
		return "", false
	}
	switch el.A(NSText, "display") {
	case "name-and-extension":
		return name, true
	case "name":
		return office.FileStem(name), true
	}
	return "", false
}
