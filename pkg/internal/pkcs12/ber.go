package pkcs12

import (
	"encoding/asn1"
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/ber"
)

// toDER returns the DER encoding of data, which must hold exactly one BER
// value: exporters write indefinite lengths and strings in chunks (see
// [ber.ToDER]), which [asn1.Unmarshal] rejects.
func toDER(data []byte) ([]byte, error) {
	der, rest, err := ber.ToDER(data)
	switch {
	case errors.Is(err, ber.ErrLimit):
		return nil, fmt.Errorf("%w: %w", ErrLimit, err)
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	case len(rest) != 0:
		return nil, fmt.Errorf("%w: %d bytes after the value", ErrMalformed, len(rest))
	}
	return der, nil
}

// octets returns the value of a string [toDER] encoded, whatever its tag, so it
// reads an OCTET STRING and the implicitly tagged [0] of an
// EncryptedContentInfo alike. The tag hides from toDER that the latter is a
// string, so one written in chunks still holds them (X.690, 8.7.3).
func octets(v asn1.RawValue) ([]byte, error) {
	if !v.IsCompound {
		return v.Bytes, nil
	}
	var out []byte
	for rest := v.Bytes; len(rest) > 0; {
		var chunk []byte
		var err error
		if rest, err = asn1.Unmarshal(rest, &chunk); err != nil {
			return nil, fmt.Errorf("%w: string chunk: %w", ErrMalformed, err)
		}
		out = append(out, chunk...)
	}
	return out, nil
}
