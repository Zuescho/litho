package svg

import (
	"bytes"

	"golang.org/x/net/html"
)

// elementCost is what one element of a parsed drawing costs the
// conversion's memory budget for as long as its [Document] lives: its node
// of the parsed tree, 112 bytes on a 64-bit platform, its slots in the
// document's indexes, its parsed declarations and its computed style once
// drawn. What a drawing's rendering holds is charged apart, by the page
// that holds it.
//
// # Corpus evidence
//
//   - probe, svg: 20,000 elements of each kind, parsed and drawn once at
//     the default size, hold 177 bytes of live heap an empty g, 577 a rect
//     of five attributes and 988 a circle of a style attribute, rendering
//     included (TestTreeCostCoversTheTree).
const elementCost = 384

// attrCost is what one attribute of a parsed drawing costs the
// conversion's memory budget: its three strings' headers, 48 bytes, twice
// over for the room a growing slice leaves, and the tokenizer's span of
// it while its element is read. Its name and value are charged by the
// byte.
//
// # Corpus evidence
//
//   - probe, svg: one element of 400,000 attributes peaks at 238 bytes of
//     live heap an attribute while it is parsed, the slices of its
//     attributes growing.
const attrCost = 128

// textNodeCost is what one text or comment node of a parsed drawing costs
// the conversion's memory budget: its node. Its characters are charged by
// the byte.
const textNodeCost = 128

// treeCost returns what the tree the HTML parser builds of the SVG text
// data holds ([elementCost], [attrCost], [textNodeCost] and the bytes of
// its text and attributes), read with the parser's tokenizer, which
// holds no token: the charge comes before the tree is built.
func treeCost(data []byte) int64 {
	z := html.NewTokenizer(bytes.NewReader(data))
	var cost int64
	for {
		switch z.Next() {
		case html.ErrorToken:
			return cost
		case html.StartTagToken, html.SelfClosingTagToken:
			cost += elementCost
			for more := true; more; {
				var k, v []byte
				k, v, more = z.TagAttr()
				if k == nil && !more {
					break
				}
				cost += attrCost + int64(len(k)+len(v))
			}
		case html.TextToken, html.CommentToken:
			cost += textNodeCost + int64(len(z.Raw()))
		case html.EndTagToken, html.DoctypeToken:
		}
	}
}
