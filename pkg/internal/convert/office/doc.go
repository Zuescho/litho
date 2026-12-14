// Package office holds what the Office document converters share: the
// options docx.Convert, odt.Convert, xlsx.Convert, ods.Convert and
// csv.Convert take, the errors they return, and the caps their package
// readers hold a zip archive to ([MaxPackageEntries], [MaxPackageBytes],
// [InflateLimit]), and what Microsoft Office reads from the faces it
// prints ([LineShares], [Underline]). A converter reads its document
// model, builds a layout.Node tree in the vocabulary of css.Style, and
// lays it out with layout.Layout; it never touches CSS syntax. The spreadsheet
// converters share the model and the builder of the sheet package.
package office
