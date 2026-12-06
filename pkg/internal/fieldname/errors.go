package fieldname

import "errors"

// ErrFormTooLarge reports a form that a walk cannot read whole within its
// bounds: the fields it reads, the depth of its field tree, or the text its
// names, values and options make ([Text]). A walk whose result lists the form
// or its signatures returns it rather than a list cut short, which would read
// as a form without the fields past the bound; a search for a field returns it
// rather than "not found" when the field may lie past the bound. The bounds
// are anti-DoS guards, not spec-mandated.
var ErrFormTooLarge = errors.New("form too large")
