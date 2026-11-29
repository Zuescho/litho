package ooxml

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// nestedPackages returns a package holding the packages inner names, each
// the minimal package with a part big.txt of 200 bytes and a part
// many.xml of 100 elements.
func nestedPackages(t *testing.T, inner ...string) *Package {
	t.Helper()
	files := minimalPackage()
	in := minimalPackage()
	in["big.txt"] = strings.Repeat("x", 200)
	in["many.xml"] = "<r>" + strings.Repeat("<e/>", 99) + "</r>"
	for _, name := range inner {
		files[name] = string(buildZip(t, in))
	}
	p, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestOpenPart_SharesTheByteAllowance refuses a nested package's part at
// the byte where the count it shares with the package it came from passes
// office.MaxPackageBytes.
func TestOpenPart_SharesTheByteAllowance(t *testing.T) {
	t.Parallel()
	p := nestedPackages(t, "inner.docx")
	n, err := p.OpenPart(t.Context(), "inner.docx")
	if err != nil {
		t.Fatal(err)
	}
	if n.spent != p.spent {
		t.Fatal("the nested package keeps counts of its own")
	}
	p.spent.read = office.MaxPackageBytes - 100
	if _, err := n.Read("big.txt"); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Fatalf("reading 200 bytes with 100 left: %v, want ErrInputTooLarge", err)
	}
	if p.spent.read != office.MaxPackageBytes+1 {
		t.Errorf("shared count %d, want the allowance plus the one byte that passed it", p.spent.read)
	}
}

// TestOpenPart_SharesTheElementCount refuses a nested package's part once
// the element count it shares passes MaxElements.
func TestOpenPart_SharesTheElementCount(t *testing.T) {
	t.Parallel()
	p := nestedPackages(t, "inner.docx")
	n, err := p.OpenPart(t.Context(), "inner.docx")
	if err != nil {
		t.Fatal(err)
	}
	p.spent.elements = MaxElements - 50
	if _, err := n.ParseXML(t.Context(), "many.xml", nil); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Fatalf("parsing 100 elements with 50 left: %v, want ErrInputTooLarge", err)
	}
}

// TestOpenPart_NestedPackagesAddUp counts the reads of two nested
// packages opened in turn, and the reads of their parts, in the one
// count of the package they came from.
func TestOpenPart_NestedPackagesAddUp(t *testing.T) {
	t.Parallel()
	p := nestedPackages(t, "a.docx", "b.docx")
	before := p.spent.read
	var opened int64
	for _, name := range []string{"a.docx", "b.docx"} {
		at := p.spent.read
		n, err := p.OpenPart(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := n.Read("big.txt"); err != nil {
			t.Fatal(err)
		}
		opened += p.spent.read - at
		if p.spent.read-at <= 200 {
			t.Errorf("%s added %d bytes, want its own bytes and its part's 200", name, p.spent.read-at)
		}
	}
	if p.spent.read-before != opened {
		t.Errorf("count rose by %d, want %d", p.spent.read-before, opened)
	}
}
