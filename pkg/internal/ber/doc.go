// Package ber re-encodes ASN.1 values written in BER, the Basic Encoding Rules
// of ITU-T X.690, in the definite lengths DER requires, so encoding/asn1 reads
// them. A CMS SignedData (RFC 5652) and a PKCS #12 store (RFC 7292) may both be
// BER, and streaming encoders write them so: indefinite lengths, and strings
// split in chunks.
package ber
