package hyphenation

import _ "embed" // the packed tries

//go:generate go run ../../../cmd/gen-hyphenation -dir .

// The packed tries, one a language, as cmd/gen-hyphenation writes them.
var (
	//go:embed packed/en-us.bin
	packedEnUS string
	//go:embed packed/en-gb.bin
	packedEnGB string
	//go:embed packed/de-1996.bin
	packedDE1996 string
	//go:embed packed/fr.bin
	packedFR string
	//go:embed packed/es.bin
	packedES string
	//go:embed packed/it.bin
	packedIT string
	//go:embed packed/pt.bin
	packedPT string
	//go:embed packed/nl.bin
	packedNL string
)
