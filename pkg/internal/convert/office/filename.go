package office

import (
	"path"
	"strings"
	"unicode"
)

// FileName returns name, a file name or a path of any system, as the fields
// of a document show it: without its folders, which belong to the machine
// that converts and not to the document, and without control characters.
func FileName(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
}

// FileStem returns a file name without its extension.
func FileStem(name string) string {
	if stem := strings.TrimSuffix(name, path.Ext(name)); stem != "" {
		return stem
	}
	return name
}
