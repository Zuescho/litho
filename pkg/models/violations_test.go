package models

import "testing"

// TestViolationError pins the three shapes of [Violation.Error]: Message
// with the context, Description when Message is empty, and no brackets when
// Context is empty.
func TestViolationError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		v    Violation
		want string
	}{
		{
			name: "message",
			v: Violation{
				Clause: "6.4", TestNumber: 6,
				Description: "The ca key, if present in an ExtGState dictionary, shall have the value 1.0",
				Message:     "An ExtGState dictionary contains the ca key (fill alpha) with value 0.5 other than 1.0",
				Context:     "page 1, ExtGState H",
			},
			want: "clause 6.4 test 6: An ExtGState dictionary contains the ca key (fill alpha) with value 0.5 other than 1.0 [page 1, ExtGState H]",
		},
		{
			name: "no message",
			v: Violation{
				Clause: "CII_SCH", TestNumber: 2,
				Description: "[BR-CO-25] payment due date or payment terms required",
				Context:     "/rsm:CrossIndustryInvoice",
			},
			want: "clause CII_SCH test 2: [BR-CO-25] payment due date or payment terms required [/rsm:CrossIndustryInvoice]",
		},
		{
			name: "no context",
			v: Violation{
				Clause: "6.7.3", TestNumber: 6,
				Description: "The value of Creator entry shall be equivalent to xmp:CreatorTool",
				Message:     `The value of Creator entry from the document Info dictionary and its matching XMP property "xmp:CreatorTool" are not equivalent (Info /Creator = Acme, XMP xmp:CreatorTool = null)`,
			},
			want: `clause 6.7.3 test 6: The value of Creator entry from the document Info dictionary and its matching XMP property "xmp:CreatorTool" are not equivalent (Info /Creator = Acme, XMP xmp:CreatorTool = null)`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.v.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}
