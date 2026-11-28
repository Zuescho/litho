package metafile

import "errors"

// ErrMalformed reports a metafile whose header does not read: too short,
// of the wrong signature, or stating sizes its bytes do not hold.
var ErrMalformed = errors.New("metafile: malformed")

// ErrUnknownFormat reports data that is neither an EMF nor a WMF.
var ErrUnknownFormat = errors.New("metafile: not an EMF or WMF picture")
