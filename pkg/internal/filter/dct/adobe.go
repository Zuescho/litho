package dct

import "encoding/binary"

// adobeSegmentBytes is the length of the data of an Adobe APP14 segment: the
// name, a version, two sets of flags and the colour transform (Adobe
// Technical Note #5116, 18). A shorter one is no Adobe marker to [Decode].
const adobeSegmentBytes = 12

// AdobeMarked reports whether a JPEG carries an Adobe APP14 segment before
// its first scan (Adobe Technical Note #5116, 18). The four components of
// such a file are stored inverted, 255 for no ink, whether its colour
// transform says CMYK (0) or YCCK (2), and [Decode] hands them on inverted: a
// PDF image needs a /Decode array of [1 0] a component to show its colours
// (ISO 32000-1, 8.9.5.2). Four components without the marker are CMYK as
// they are. It reads the marker segments alone.
func AdobeMarked(data []byte) bool {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return false
	}
	i := 2
	for i < len(data) && data[i] == 0xFF {
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return false
		}
		marker := data[i]
		i++
		if marker >= 0xD0 && marker <= 0xD8 {
			continue
		}
		if marker == 0xDA || marker == 0xD9 || i+2 > len(data) {
			return false
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			return false
		}
		if marker == 0xEE && segLen >= 2+adobeSegmentBytes && string(data[i+2:i+7]) == "Adobe" {
			return true
		}
		i += segLen
	}
	return false
}
