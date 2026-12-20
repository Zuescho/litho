package content

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

var (
	// errPartNotAStream is why [ParsePageContent] leaves out a part of a
	// /Contents array that is no stream: ISO 32000-1, 7.7.3.3, Table 30 makes
	// each element one.
	errPartNotAStream = fmt.Errorf("%w: /Contents element is not a stream", document.ErrMalformedPDF)

	// errPartPastUndecodableFilter is why [ParsePageContent], reading as a
	// viewer does, leaves out a part whose filter chain holds a filter litho
	// cannot decode before one it can.
	errPartPastUndecodableFilter = errors.New("content stream decodes past a filter litho cannot decode")
)
