package ooxml

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// MaxElements caps the XML elements parsed from one package, all parts
// together. Anti-DoS guard, not spec-mandated: a five-hundred-page report
// holds about half a million elements, and the tree costs a few hundred
// bytes an element.
const MaxElements = 2_000_000

// MaxDepth caps the nesting of XML elements. Anti-DoS guard, not
// spec-mandated: tables nested in tables, content controls and drawings
// rarely pass forty levels, and the converters walk the tree recursively.
const MaxDepth = 256

// The namespaces the converters read, in their Transitional form (ECMA-376
// Part 1, Annex A; the Microsoft extensions of MS-ODRAWXML and MS-DOCX).
const (
	NSW    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	NSR    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	NSA    = "http://schemas.openxmlformats.org/drawingml/2006/main"
	NSWP   = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	NSPic  = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	NSM    = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	NSMC   = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	NSWPS  = "http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
	NSWPG  = "http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"
	NSWP14 = "http://schemas.microsoft.com/office/word/2010/wordprocessingDrawing"
	NSW14  = "http://schemas.microsoft.com/office/word/2010/wordml"
	NSW15  = "http://schemas.microsoft.com/office/word/2012/wordml"
	NSV    = "urn:schemas-microsoft-com:vml"
	NSO    = "urn:schemas-microsoft-com:office:office"
	NSW10  = "urn:schemas-microsoft-com:office:word"
	NSASVG = "http://schemas.microsoft.com/office/drawing/2016/SVG/main"
	NSCP   = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
	NSDC   = "http://purl.org/dc/elements/1.1/"
)

// strictNSPrefix starts every ISO/IEC 29500 Strict namespace; the
// Transitional one inserts the year (ISO/IEC 29500-1, Annex A).
const strictNSPrefix = "http://purl.oclc.org/ooxml/"

// Element is one XML element of a part: its namespace URI and local name,
// its attributes but the namespace declarations, its child elements, and
// its character data. Character data that is only whitespace around child
// elements is dropped; an element without children keeps its text as
// written.
type Element struct {
	Space, Local string
	Attrs        []xml.Attr
	Children     []*Element
	Text         string
}

// Is reports whether e is the element space:local.
func (e *Element) Is(space, local string) bool {
	return e != nil && e.Local == local && e.Space == space
}

// Attr returns the value of the attribute local in no namespace or in
// e's own namespace, as WordprocessingML qualifies its attributes, and
// whether it is present.
func (e *Element) Attr(local string) (string, bool) {
	if e == nil {
		return "", false
	}
	for _, a := range e.Attrs {
		if a.Name.Local == local && (a.Name.Space == "" || a.Name.Space == e.Space) {
			return a.Value, true
		}
	}
	return "", false
}

// AttrNS returns the value of the attribute space:local and whether it is
// present.
func (e *Element) AttrNS(space, local string) (string, bool) {
	if e == nil {
		return "", false
	}
	for _, a := range e.Attrs {
		if a.Name.Local == local && a.Name.Space == space {
			return a.Value, true
		}
	}
	return "", false
}

// Kids returns e's children, nil for a nil e.
func (e *Element) Kids() []*Element {
	if e == nil {
		return nil
	}
	return e.Children
}

// Child returns the first child space:local, nil for none.
func (e *Element) Child(space, local string) *Element {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Local == local && c.Space == space {
			return c
		}
	}
	return nil
}

// Find returns the first descendant space:local in document order, nil
// for none.
func (e *Element) Find(space, local string) *Element {
	if e == nil {
		return nil
	}
	stack := []*Element{e}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur != e && cur.Is(space, local) {
			return cur
		}
		for _, v := range slices.Backward(cur.Children) {
			stack = append(stack, v)
		}
	}
	return nil
}

// attrOr returns e's attribute local, "" when it is absent.
func attrOr(e *Element, local string) string {
	v, _ := e.Attr(local)
	return v
}

// ParseXML parses the part name into an element tree, its markup
// compatibility resolved: an mc:AlternateContent is replaced by the
// content of its first mc:Choice whose Requires names only namespaces of
// understood, else by its mc:Fallback (ECMA-376 Part 3, 10.2). It fails
// with [ErrNoPart] for a missing part, office.ErrMalformed for XML that
// does not parse or declares a document type, and limits.ErrInputTooLarge
// past [MaxElements] for the package or [MaxDepth].
func (p *Package) ParseXML(ctx context.Context, name string, understood []string) (*Element, error) {
	root, _, err := p.parseXML(ctx, name, understood)
	return root, err
}

// ParseXMLReleasable is [Package.ParseXML] for a caller that drops the
// tree before the conversion ends: release gives back what the parse
// charged the memory budget for its elements, once the caller holds no
// element of the tree, nor anything that keeps one alive, but kept of
// them, the elements the caller still holds. The charge of the tree's
// strings stays, as an [office.TreeHold] keeps it: the caller may keep
// character data and attribute values, which share no bytes with the
// elements. It is never nil.
func (p *Package) ParseXMLReleasable(ctx context.Context, name string, understood []string) (root *Element, release func(kept int64), err error) {
	root, hold, err := p.parseXML(ctx, name, understood)
	if err != nil {
		return nil, func(int64) {}, err
	}
	return root, func(kept int64) { hold.Drop(hold.Nodes() - max(kept, 0)) }, nil
}

// parseXML is [Package.ParseXML] returning what the tree holds of the
// memory budget.
func (p *Package) parseXML(ctx context.Context, name string, understood []string) (*Element, office.TreeHold, error) {
	// The decoder reads the part as it inflates, one token at a time: no
	// copy of the part is held, only the tree and one token of at most
	// office.MaxXMLTokenBytes.
	rc, err := p.open(name)
	if err != nil {
		return nil, office.TreeHold{}, err
	}
	defer rc.Close() //nolint:errcheck // a read-only zip entry has nothing to flush
	root, hold, err := parse(ctx, office.NewTokenReader(rc, office.MaxXMLTokenBytes), understood, &p.spent.elements)
	if err != nil {
		return nil, office.TreeHold{}, fmt.Errorf("parsing %s: %w", name, err)
	}
	return root, hold, nil
}

// Parse parses data as [Package.ParseXML] does a part, against a budget of
// [MaxElements] of its own. data is held whole, so a token may take all of
// it.
func Parse(ctx context.Context, data []byte, understood []string) (*Element, error) {
	n := 0
	root, _, err := parse(ctx, office.NewTokenReader(bytes.NewReader(data), int64(len(data))+1), understood, &n)
	return root, err
}

// elementsPerCharge is how many elements the parser reads between two
// charges of the memory budget and checks of the context.
const elementsPerCharge = 4096

// errDocType reports a document type declaration, which no OOXML part
// carries and which could name external entities.
var errDocType = errors.New("a document type declaration")

// openTextStep is how many bytes of an element's character data the
// parser gathers before it counts them, while the element is still open.
const openTextStep = 1 << 20

// parseFrame is an element the parser has opened and not closed. Its
// character data is its first token's string, and once a second token
// comes, comments or processing instructions between them, gathered in
// more until the element ends, so a text split into many tokens is copied
// once, not once a token. counted is how much of it the parse's
// [office.TextCharge] has counted.
type parseFrame struct {
	el      *Element
	ns      map[string]string
	raw     xml.Name
	text    string
	more    []byte
	split   bool
	counted int
}

// size returns the bytes of character data f holds.
func (f *parseFrame) size() int {
	if f.split {
		return len(f.more)
	}
	return len(f.text)
}

// blank reports whether f holds only whitespace.
func (f *parseFrame) blank() bool {
	if f.split {
		return len(bytes.TrimSpace(f.more)) == 0
	}
	return strings.TrimSpace(f.text) == ""
}

// parse is [Parse] over in, with the package's element count. It returns
// what the tree holds of the memory budget.
func parse(ctx context.Context, in *office.TokenReader, understood []string, count *int) (*Element, office.TreeHold, error) {
	var charged int64
	dec := xml.NewDecoder(in)
	dec.Strict = true
	dec.CharsetReader = charsetReader
	mem := limits.BudgetFrom(ctx)
	strs := office.NewTextCharge(mem)
	doc := &Element{}
	stack := []parseFrame{{el: doc, ns: map[string]string{"xml": "http://www.w3.org/XML/1998/namespace"}}}
	for {
		tok, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, limits.ErrInputTooLarge) || errors.Is(err, office.ErrMalformed) {
			return nil, office.TreeHold{}, err
		}
		if err != nil {
			return nil, office.TreeHold{}, fmt.Errorf("%w: %w", office.ErrMalformed, err)
		}
		in.Mark()
		switch t := tok.(type) {
		case xml.StartElement:
			*count++
			strs.Element()
			if *count > MaxElements {
				return nil, office.TreeHold{}, fmt.Errorf("%w: more than %d XML elements", limits.ErrInputTooLarge, MaxElements)
			}
			if *count%elementsPerCharge == 0 {
				if err := mem.ChargeUnits(elementsPerCharge, limits.XMLElementCost, "XML trees"); err != nil {
					return nil, office.TreeHold{}, err
				}
				charged += elementsPerCharge * limits.XMLElementCost
				if err := ctx.Err(); err != nil {
					return nil, office.TreeHold{}, err
				}
			}
			if len(stack) > MaxDepth {
				return nil, office.TreeHold{}, fmt.Errorf("%w: XML nested deeper than %d", limits.ErrInputTooLarge, MaxDepth)
			}
			parent := &stack[len(stack)-1]
			ns := parent.ns
			copied := false
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					if !copied {
						copied = true
						ns = make(map[string]string, len(parent.ns)+4)
						maps.Copy(ns, parent.ns)
					}
					prefix := a.Name.Local
					if a.Name.Space == "" {
						prefix = ""
					}
					ns[prefix] = normalizeNS(a.Value)
				}
			}
			el := &Element{Space: resolvePrefix(ns, t.Name.Space, true), Local: t.Name.Local}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					continue
				}
				a.Name.Space = resolvePrefix(ns, a.Name.Space, false)
				el.Attrs = append(el.Attrs, a)
				if err := strs.Add(len(a.Value)); err != nil {
					return nil, office.TreeHold{}, err
				}
			}
			if el.Is(NSMC, "Choice") {
				// Requires lists prefixes in the scope of the Choice.
				var uris []string
				for prefix := range strings.FieldsSeq(attrOr(el, "Requires")) {
					uris = append(uris, resolvePrefix(ns, prefix, false))
				}
				el.Attrs = append(el.Attrs, xml.Attr{Name: xml.Name{Local: requiresURIs}, Value: strings.Join(uris, " ")})
			}
			if len(parent.el.Children) == 0 && parent.blank() {
				*parent = parseFrame{el: parent.el, ns: parent.ns, raw: parent.raw}
			}
			parent.el.Children = append(parent.el.Children, el)
			stack = append(stack, parseFrame{el: el, ns: ns, raw: t.Name})
		case xml.EndElement:
			if len(stack) <= 1 {
				return nil, office.TreeHold{}, fmt.Errorf("%w: unbalanced end element", office.ErrMalformed)
			}
			top := stack[len(stack)-1]
			if top.raw != t.Name {
				return nil, office.TreeHold{}, fmt.Errorf("%w: end element %s:%s does not close %s:%s", office.ErrMalformed, warn.Shown(t.Name.Space), warn.Shown(t.Name.Local), warn.Shown(top.raw.Space), warn.Shown(top.raw.Local))
			}
			el := top.el
			if err := strs.Add(top.size() - top.counted); err != nil {
				return nil, office.TreeHold{}, err
			}
			el.Text = top.text
			if top.split {
				el.Text = string(top.more)
			}
			stack = stack[:len(stack)-1]
			if el.Is(NSMC, "AlternateContent") {
				parent := stack[len(stack)-1].el
				parent.Children = parent.Children[:len(parent.Children)-1]
				parent.Children = append(parent.Children, chooseAlternate(el, understood)...)
			}
		case xml.CharData:
			cur := &stack[len(stack)-1]
			if len(cur.el.Children) > 0 && len(bytes.TrimSpace(t)) == 0 {
				continue
			}
			switch {
			case cur.split:
				cur.more = append(cur.more, t...)
			case cur.text == "":
				cur.text = string(t)
			default:
				cur.more = append(append(make([]byte, 0, 2*(len(cur.text)+len(t))), cur.text...), t...)
				cur.text, cur.split = "", true
			}
			if n := cur.size() - cur.counted; n >= openTextStep {
				if err := strs.Add(n); err != nil {
					return nil, office.TreeHold{}, err
				}
				cur.counted = cur.size()
			}
		case xml.Directive:
			if bytes.HasPrefix(bytes.TrimSpace(t), []byte("DOCTYPE")) {
				return nil, office.TreeHold{}, fmt.Errorf("%w: %w", office.ErrMalformed, errDocType)
			}
		}
	}
	if len(stack) != 1 {
		return nil, office.TreeHold{}, fmt.Errorf("%w: unclosed element", office.ErrMalformed)
	}
	if err := strs.Settle(); err != nil {
		return nil, office.TreeHold{}, err
	}
	if len(doc.Children) > 0 {
		return doc.Children[0], strs.Hold(charged + strs.Charged()), nil
	}
	return nil, office.TreeHold{}, fmt.Errorf("%w: no root element", office.ErrMalformed)
}

// charsetReader passes through a part whose declaration names UTF-8 or
// UTF-16, the two encodings of XML content (ECMA-376 Part 2, M1.17): the
// token reader has decoded UTF-16 by its byte order mark, which XML 1.0,
// 4.3.3 requires of it. Any other name fails with office.ErrMalformed.
func charsetReader(label string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "utf-8", "utf8", "utf-16", "utf16", "utf-16le", "utf-16be":
		return input, nil
	}
	return nil, fmt.Errorf("%w: the XML encoding %q is not UTF-8 or UTF-16", office.ErrMalformed, warn.Shown(label))
}

// requiresURIs is the attribute the parser adds to an mc:Choice: the
// namespace URIs its Requires prefixes stand for.
const requiresURIs = "\x00requires"

// chooseAlternate returns what an mc:AlternateContent stands for: the
// children of its first Choice whose required namespaces are all
// understood, else of its Fallback, else nothing (ECMA-376 Part 3,
// 10.2.1).
func chooseAlternate(ac *Element, understood []string) []*Element {
	for _, c := range ac.Children {
		if !c.Is(NSMC, "Choice") {
			continue
		}
		uris, _ := c.Attr(requiresURIs)
		ok := uris != ""
		for u := range strings.FieldsSeq(uris) {
			if !contains(understood, u) {
				ok = false
				break
			}
		}
		if ok {
			return c.Children
		}
	}
	if fb := ac.Child(NSMC, "Fallback"); fb != nil {
		return fb.Children
	}
	return nil
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

// resolvePrefix returns the namespace URI prefix stands for in scope ns:
// the default namespace for an element without prefix, no namespace for
// an attribute without one, the prefix itself when it is undeclared.
func resolvePrefix(ns map[string]string, prefix string, element bool) string {
	if prefix == "" && !element {
		return ""
	}
	if uri, ok := ns[prefix]; ok {
		return uri
	}
	return prefix
}

// GraphicURI returns the uri of a graphicData element (ECMA-376 Part 1,
// 20.1.2.2.17), which names the kind of its graphic as a namespace, in its
// Transitional form: a Strict document names it by the Strict namespace
// (ISO/IEC 29500-1:2016, 20.1.2.2.17 and Annex A), which the parser maps
// for element names and not for attribute values. "" for a nil element or
// one without a uri.
func GraphicURI(data *Element) string {
	v, _ := data.Attr("uri")
	return normalizeNS(v)
}

// normalizeNS maps an ISO/IEC 29500 Strict namespace to its Transitional
// form: http://purl.oclc.org/ooxml/<area>/<name> is
// http://schemas.openxmlformats.org/<area>/2006/<name>.
func normalizeNS(uri string) string {
	rest, ok := strings.CutPrefix(uri, strictNSPrefix)
	if !ok {
		return uri
	}
	area, name, ok := strings.Cut(rest, "/")
	if !ok {
		return uri
	}
	return "http://schemas.openxmlformats.org/" + area + "/2006/" + name
}
