package models

// CompactionReport says what the compaction passes of one write left as they
// were rather than reduce, recompress or subset, reported through
// [github.com/gotenberg/litho/pkg/pdf.WithCompactionReport]. Each map counts
// by reason, a stable sentence naming the damage or the limit that kept a
// pass from reading the object; it is nil when the pass left nothing for a
// reason, and JSON writes its keys sorted. An object a pass leaves because
// its answer is no smaller is not counted: that is the pass's ordinary
// answer. Concurrent reads of a value are safe; a write needs
// synchronization.
type CompactionReport struct {
	// ImagesKept counts the images that
	// [github.com/gotenberg/litho/pkg/pdf.WithImageQuality] and
	// [github.com/gotenberg/litho/pkg/pdf.WithMaxImageDPI] left as they
	// were.
	ImagesKept map[string]int `json:"imagesKept"`
	// RecompressionKept counts the images
	// [github.com/gotenberg/litho/pkg/pdf.WithImageRecompression] left as
	// they were because a budget or damage kept it from reading them.
	RecompressionKept map[string]int `json:"recompressionKept"`
	// FontsLeftWhole counts the font program objects
	// [github.com/gotenberg/litho/pkg/pdf.WithFontSubsetting] left whole
	// while it subset others.
	FontsLeftWhole map[string]int `json:"fontsLeftWhole"`
	// FontsNotSubset says why font subsetting subset no font at all, such
	// as "the document holds a signature". It is "" when fonts were subset
	// or subsetting was not asked for.
	FontsNotSubset string `json:"fontsNotSubset"`
}
