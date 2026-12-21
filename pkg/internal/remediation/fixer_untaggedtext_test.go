package remediation

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// partlyTaggedPDF builds a document whose page i draws bodies[i] and tags one
// paragraph, MCID 0, through a /ParentTree: catalog 1, pages 2, structure
// tree root 3, Document 4, the paragraphs from 5, then the pages, their
// contents and the font. When shared is set, every page draws the first
// content stream.
func partlyTaggedPDF(shared bool, bodies ...string) []byte {
	n := len(bodies)
	pageNum := func(i int) int { return 5 + n + i }
	contentNum := func(i int) int { return 5 + 2*n + i }
	fontNum := 5 + 3*n
	var kids, paras, nums []string
	for i := range n {
		kids = append(kids, fmt.Sprintf("%d 0 R", pageNum(i)))
		paras = append(paras, fmt.Sprintf("%d 0 R", 5+i))
		nums = append(nums, fmt.Sprintf("%d [%d 0 R]", i, 5+i))
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n),
		fmt.Sprintf("<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [%s] >> /ParentTreeNextKey %d >>", strings.Join(nums, " "), n),
		fmt.Sprintf("<< /Type /StructElem /S /Document /P 3 0 R /K [%s] >>", strings.Join(paras, " ")),
	}
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 4 0 R /Pg %d 0 R /K 0 >>", pageNum(i)))
	}
	for i := range n {
		c := contentNum(i)
		if shared {
			c = contentNum(0)
		}
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R"+
			" /Resources << /Font << /F1 %d 0 R >> >> /StructParents %d >>", c, fontNum, i))
	}
	for _, body := range bodies {
		objs = append(objs, "<< /Length "+strconv.Itoa(len(body))+" >>\nstream\n"+body+"\nendstream")
	}
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	return buildStructPDF(objs...)
}

// pageMarks returns the operators of page objNum's content as the fixer left
// it, each marked-content operator followed by its tag and its MCID, if any.
func pageMarks(ctx context.Context, t *testing.T, doc *document.Document, alloc *writer.ObjAllocator, objNum int) string {
	t.Helper()
	page := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: objNum})
	data, err := liveContentBytes(ctx, alloc, doc, page["Contents"])
	if err != nil {
		t.Fatalf("page content: %v", err)
	}
	ops, err := content.ParseStreamData(ctx, data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var got []string
	for _, op := range ops {
		switch op.Operator {
		case "BDC", "BMC":
			tag, _ := op.Operands[0].(ast.PdfName)
			s := op.Operator + ":" + string(tag)
			if len(op.Operands) > 1 {
				if d, ok := op.Operands[1].(ast.PdfDict); ok {
					if m, ok := d["MCID"].(ast.PdfInt); ok {
						s += strconv.Itoa(int(m))
					}
					if st, ok := d["Subtype"].(ast.PdfName); ok {
						s += "/" + string(st)
					}
				}
			}
			got = append(got, s)
		case "BT", "ET", "Tf", "Td":
		default:
			got = append(got, op.Operator)
		}
	}
	return strings.Join(got, " ")
}

// TestFixContentArtifact_TagsUntaggedText pins that the untagged text of a
// tagged page is tagged as paragraphs, not hidden as artifacts (ISO 14289-1,
// 7.1): each paragraph a /P element of its own, placed in the Document by its
// position against the page's tagged text, its MCIDs past the page's and
// registered in its /ParentTree array, while a path stays an artifact.
func TestFixContentArtifact_TagsUntaggedText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body := "BT /F1 12 Tf 72 600 Td (Untagged above) Tj ET" +
		" /P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Tagged body) Tj ET EMC" +
		" BT /F1 12 Tf 72 400 Td (First line below) Tj 0 -14 Td (second line) Tj 0 -60 Td (Another paragraph) Tj ET" +
		" 0 0 5 5 re f"
	doc, alloc := newTestDoc(t, partlyTaggedPDF(false, body))
	descs, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1")
	if err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	const want = "BDC:P1 Tj EMC BDC:P0 Tj EMC BDC:P2 Tj Tj EMC BDC:P3 Tj EMC BMC:Artifact re f EMC"
	if got := pageMarks(ctx, t, doc, alloc, 6); got != want {
		t.Errorf("page reads %q, want %q", got, want)
	}
	if !slices.ContainsFunc(descs, func(d string) bool { return strings.HasPrefix(d, "tagged 3 untagged text block(s) of 1") }) {
		t.Errorf("descriptions = %v, want three blocks tagged", descs)
	}

	docElem := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 4})
	kids, _ := docElem["K"].(ast.PdfArray)
	if len(kids) != 4 {
		t.Fatalf("Document /K = %v, want four kids", docElem["K"])
	}
	if kids[1] != (ast.PdfIndirectRef{ObjectNum: 5}) {
		t.Errorf("Document /K = %v, want the tagged paragraph second", kids)
	}
	wantK := []ast.PdfObject{ast.PdfInt(1), nil, ast.PdfArray{ast.PdfInt(2)}, ast.PdfInt(3)}
	root := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 3})
	nums, _ := root["ParentTree"].(ast.PdfDict)["Nums"].(ast.PdfArray)
	slots, _ := nums[1].(ast.PdfArray)
	if len(slots) != 4 {
		t.Fatalf("ParentTree slots = %v, want four", slots)
	}
	for i, kid := range kids {
		if i == 1 {
			continue
		}
		ref := kid.(ast.PdfIndirectRef)
		elem := resolveFromAllocOrDoc(ctx, alloc, doc, ref)
		if elem["S"] != ast.PdfName("P") || elem["P"] != (ast.PdfIndirectRef{ObjectNum: 4}) || elem["Pg"] != (ast.PdfIndirectRef{ObjectNum: 6}) {
			t.Errorf("kid %d = %v, want a /P of the Document on page 6", i, elem)
		}
		mcids := structElemMCIDs(ctx, doc, elem["K"])
		if want := structElemMCIDs(ctx, doc, wantK[i]); !slices.Equal(mcids, want) {
			t.Errorf("kid %d /K = %v, want MCIDs %v", i, elem["K"], want)
		}
		for _, m := range mcids {
			if slots[m] != ref {
				t.Errorf("ParentTree slot %d = %v, want %v", m, slots[m], ref)
			}
		}
	}
}

// TestFixContentArtifact_PageFurniture pins that untagged text repeated at one
// place in the margin of every page, and a page number, are pagination
// artifacts, while a margin line on one page only and the untagged body are
// tagged.
func TestFixContentArtifact_PageFurniture(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	page := func(n int, extra string) string {
		return "/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Body of the page) Tj ET EMC" +
			" BT /F1 9 Tf 72 760 Td (Annual Report) Tj ET" +
			fmt.Sprintf(" BT /F1 9 Tf 300 30 Td (Page %d) Tj ET", n) +
			fmt.Sprintf(" BT /F1 12 Tf 72 450 Td (Loose body text %d) Tj ET", n) + extra
	}
	doc, alloc := newTestDoc(t, partlyTaggedPDF(false,
		page(1, " BT /F1 9 Tf 72 730 Td (Draft) Tj ET"), page(2, ""), page(3, "")))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	for i, want := range []string{
		"BDC:P0 Tj EMC BDC:Artifact/Header Tj EMC BDC:Artifact/Footer Tj EMC BDC:P1 Tj EMC BDC:P2 Tj EMC",
		"BDC:P0 Tj EMC BDC:Artifact/Header Tj EMC BDC:Artifact/Footer Tj EMC BDC:P1 Tj EMC",
		"BDC:P0 Tj EMC BDC:Artifact/Header Tj EMC BDC:Artifact/Footer Tj EMC BDC:P1 Tj EMC",
	} {
		if got := pageMarks(ctx, t, doc, alloc, 8+i); got != want {
			t.Errorf("page %d reads %q, want %q", i+1, got, want)
		}
	}
}

// TestFixContentArtifact_SharedContentsKeepText pins that untagged text on
// pages sharing one content stream, which one set of MCIDs cannot serve, is
// left as it is for the residual, while the path beside it is an artifact.
func TestFixContentArtifact_SharedContentsKeepText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Tagged) Tj ET EMC BT /F1 12 Tf 72 400 Td (Untagged) Tj ET 0 0 5 5 re f"
	doc, alloc := newTestDoc(t, partlyTaggedPDF(true, body, body))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	const want = "BDC:P0 Tj EMC Tj BMC:Artifact re f EMC"
	for _, objNum := range []int{7, 8} {
		if got := pageMarks(ctx, t, doc, alloc, objNum); got != want {
			t.Errorf("page %d reads %q, want %q", objNum, got, want)
		}
	}
}

// TestFixContentArtifact_TagsUnregisteredPage pins that a tagged page the
// /ParentTree holds no entry for yet still has its untagged text tagged: the
// paragraph is placed after the element holding the text above it, and the
// page gets an entry holding both, which the parent-tree fixer keeps.
func TestFixContentArtifact_TagsUnregisteredPage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Tagged body) Tj ET EMC BT /F1 12 Tf 72 400 Td (Untagged below) Tj ET"
	data := partlyTaggedPDF(false, body)
	data = bytes.Replace(data, []byte("/ParentTree << /Nums [0 [5 0 R]] >> /ParentTreeNextKey 1"), []byte("/ParentTree << /Nums [] >>"), 1)
	doc, alloc := newTestDoc(t, data)
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	if got, want := pageMarks(ctx, t, doc, alloc, 6), "BDC:P0 Tj EMC BDC:P1 Tj EMC"; got != want {
		t.Errorf("page reads %q, want %q", got, want)
	}
	docElem := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 4})
	kids, _ := docElem["K"].(ast.PdfArray)
	if len(kids) != 2 || kids[0] != (ast.PdfIndirectRef{ObjectNum: 5}) {
		t.Fatalf("Document /K = %v, want the tagged paragraph, then the new one", docElem["K"])
	}
	elem := resolveFromAllocOrDoc(ctx, alloc, doc, kids[1].(ast.PdfIndirectRef))
	if elem["Pg"] != (ast.PdfIndirectRef{ObjectNum: 6}) || elem["K"] != ast.PdfInt(1) {
		t.Errorf("new paragraph = %v, want /Pg 6 0 R and /K 1", elem)
	}
	if _, err := fixParentTree(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixParentTree: %v", err)
	}
	root := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 3})
	nums, _ := root["ParentTree"].(ast.PdfDict)["Nums"].(ast.PdfArray)
	if len(nums) != 2 {
		t.Fatalf("ParentTree /Nums = %v, want the page registered", root["ParentTree"])
	}
	if slots, _ := nums[1].(ast.PdfArray); len(slots) != 2 || slots[1] != kids[1] {
		t.Errorf("page slots = %v, want MCID 1 on the new paragraph", nums[1])
	}
}

// paragraphsTaggedPDF builds a one-page document whose content, body, tags n
// paragraphs, MCIDs 0 to n-1, each its own /P element of the Document:
// catalog 1, pages 2, structure tree root 3, Document 4, the paragraphs from
// 5, then the page, its contents and the font.
func paragraphsTaggedPDF(body string, n int) []byte {
	pageNum := 5 + n
	var paras, slots []string
	for i := range n {
		paras = append(paras, fmt.Sprintf("%d 0 R", 5+i))
		slots = append(slots, fmt.Sprintf("%d 0 R", 5+i))
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", pageNum),
		fmt.Sprintf("<< /Type /StructTreeRoot /K 4 0 R /ParentTree << /Nums [0 [%s]] >> /ParentTreeNextKey 1 >>", strings.Join(slots, " ")),
		fmt.Sprintf("<< /Type /StructElem /S /Document /P 3 0 R /K [%s] >>", strings.Join(paras, " ")),
	}
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 4 0 R /Pg %d 0 R /K %d >>", pageNum, i))
	}
	objs = append(objs,
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R"+
			" /Resources << /Font << /F1 %d 0 R >> >> /StructParents 0 >>", pageNum+1, pageNum+2),
		"<< /Length "+strconv.Itoa(len(body))+" >>\nstream\n"+body+"\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	return buildStructPDF(objs...)
}

// documentKidMCIDs returns, for each kid of the Document element 4, the
// MCIDs it holds, joined, so a test reads the order a reader hears.
func documentKidMCIDs(ctx context.Context, t *testing.T, doc *document.Document, alloc *writer.ObjAllocator) string {
	t.Helper()
	docElem := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 4})
	kids, _ := docElem["K"].(ast.PdfArray)
	var got []string
	for _, kid := range kids {
		ref, _ := kid.(ast.PdfIndirectRef)
		elem := resolveFromAllocOrDoc(ctx, alloc, doc, ref)
		var ids []string
		for _, m := range structElemMCIDs(ctx, doc, elem["K"]) {
			ids = append(ids, strconv.Itoa(m))
		}
		got = append(got, strings.Join(ids, "+"))
	}
	return strings.Join(got, " ")
}

// TestFixContentArtifact_ColumnsReadAsDrawn pins that the untagged text of a
// two-column page is read as the producer draws it, which the tagged text of
// each column follows: the end of the left column comes before the start of
// the right one, though the right one starts higher on the page.
func TestFixContentArtifact_ColumnsReadAsDrawn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 700 Td (Left column opens) Tj ET EMC" +
		" /P <</MCID 1>> BDC BT /F1 12 Tf 72 600 Td (Left column goes on) Tj ET EMC" +
		" BT /F1 12 Tf 72 500 Td (Left column ends) Tj ET" +
		" BT /F1 12 Tf 330 700 Td (Right column opens) Tj ET" +
		" /P <</MCID 2>> BDC BT /F1 12 Tf 330 600 Td (Right column goes on) Tj ET EMC"
	doc, alloc := newTestDoc(t, paragraphsTaggedPDF(body, 3))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	if got, want := documentKidMCIDs(ctx, t, doc, alloc), "0 1 3 4 2"; got != want {
		t.Errorf("Document reads MCIDs %q, want %q", got, want)
	}
}

// TestFixContentArtifact_OutOfFlowReadByPosition pins that untagged text the
// page draws out of the flow of its tagged text is read by its position: a
// title drawn after the body it sits above comes first, as does the text of a
// pass drawn before all the tagged text, each block by where it sits.
func TestFixContentArtifact_OutOfFlowReadByPosition(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	titleLast := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 600 Td (Body of the page) Tj ET EMC" +
		" BT /F1 16 Tf 72 740 Td (Title drawn last) Tj ET"
	doc, alloc := newTestDoc(t, paragraphsTaggedPDF(titleLast, 1))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	if got, want := documentKidMCIDs(ctx, t, doc, alloc), "1 0"; got != want {
		t.Errorf("title drawn last: Document reads MCIDs %q, want %q", got, want)
	}

	passFirst := "BT /F1 12 Tf 72 700 Td (Address) Tj ET" +
		" BT /F1 12 Tf 72 400 Td (Totals) Tj ET" +
		" /P <</MCID 0>> BDC BT /F1 12 Tf 72 600 Td (Item one) Tj ET EMC" +
		" /P <</MCID 1>> BDC BT /F1 12 Tf 72 300 Td (Payment terms) Tj ET EMC"
	doc, alloc = newTestDoc(t, paragraphsTaggedPDF(passFirst, 2))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	if got, want := documentKidMCIDs(ctx, t, doc, alloc), "2 0 3 1"; got != want {
		t.Errorf("pass drawn first: Document reads MCIDs %q, want %q", got, want)
	}
}

// TestFixContentArtifact_FurnitureCountsEveryPage pins that a margin line
// repeated on a minority of a document's pages stays content even when only
// those pages hold untagged text: the pages whose text is all tagged count
// among the pages a running head must repeat on.
func TestFixContentArtifact_FurnitureCountsEveryPage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tagged := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Body of the page) Tj ET EMC"
	loose := tagged + " BT /F1 14 Tf 72 760 Td (Summary) Tj ET"
	doc, alloc := newTestDoc(t, partlyTaggedPDF(false, loose, loose, tagged, tagged, tagged))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	for _, objNum := range []int{10, 11} {
		if got, want := pageMarks(ctx, t, doc, alloc, objNum), "BDC:P0 Tj EMC BDC:P1 Tj EMC"; got != want {
			t.Errorf("page %d reads %q, want %q", objNum, got, want)
		}
	}
}

// TestFixContentArtifact_FurnitureCountsTaggedRepeats pins that a footer
// shown on every page is furniture where the producer left it untagged, even
// though it tagged it as content on most pages: its repeats count wherever it
// shows. What the producer tagged stays tagged.
func TestFixContentArtifact_FurnitureCountsTaggedRepeats(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	footer := "BT /F1 9 Tf 72 30 Td (Course notes v3) Tj ET"
	taggedFooter := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Body of the page) Tj ET " + footer + " EMC"
	looseFooter := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Body of the page) Tj ET EMC " + footer
	doc, alloc := newTestDoc(t, partlyTaggedPDF(false, looseFooter, looseFooter, taggedFooter, taggedFooter, taggedFooter))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	for objNum, want := range map[int]string{
		10: "BDC:P0 Tj EMC BDC:Artifact/Footer Tj EMC",
		11: "BDC:P0 Tj EMC BDC:Artifact/Footer Tj EMC",
		12: "BDC:P0 Tj Tj EMC",
	} {
		if got := pageMarks(ctx, t, doc, alloc, objNum); got != want {
			t.Errorf("page %d reads %q, want %q", objNum, got, want)
		}
	}
}

// elemKids returns the /K of the element objNum as fixed, and the /P of each
// kid past the first n, the elements the fixer added.
func elemKids(ctx context.Context, t *testing.T, doc *document.Document, alloc *writer.ObjAllocator, objNum, n int) (ast.PdfArray, []ast.PdfObject) {
	t.Helper()
	elem := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: objNum})
	kids, _ := elem["K"].(ast.PdfArray)
	var parents []ast.PdfObject
	for _, kid := range kids[min(n, len(kids)):] {
		ref, _ := kid.(ast.PdfIndirectRef)
		parents = append(parents, resolveFromAllocOrDoc(ctx, alloc, doc, ref)["P"])
	}
	return kids, parents
}

// TestFixContentArtifact_PlacesInPageDocument pins that a root holding one
// Document per part of the document gets the new paragraphs of a page inside
// the Document that holds the page's tagged text, not beside it under the
// root (ISO 14289-2, 8.2.5.2).
func TestFixContentArtifact_PlacesInPageDocument(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	font := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"
	page := func(contents, key int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R"+
			" /Resources << /Font << /F1 12 0 R >> >> /StructParents %d >>", contents, key)
	}
	stream := func(body string) string {
		return "<< /Length " + strconv.Itoa(len(body)) + " >>\nstream\n" + body + "\nendstream"
	}
	doc, alloc := newTestDoc(t, buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> >>",
		"<< /Type /Pages /Kids [8 0 R 9 0 R] /Count 2 >>",
		"<< /Type /StructTreeRoot /K [4 0 R 5 0 R] /ParentTree << /Nums [0 [6 0 R] 1 [7 0 R]] >> /ParentTreeNextKey 2 >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [6 0 R] >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [7 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 8 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 5 0 R /Pg 9 0 R /K 0 >>",
		page(10, 0), page(11, 1),
		stream("/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (First part) Tj ET EMC"),
		stream("/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Second part) Tj ET EMC BT /F1 12 Tf 72 400 Td (Left untagged) Tj ET"),
		font))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-2"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	if rootKids, _ := elemKids(ctx, t, doc, alloc, 3, 2); len(rootKids) != 2 {
		t.Errorf("root /K = %v, want the two Documents alone", rootKids)
	}
	kids, parents := elemKids(ctx, t, doc, alloc, 5, 1)
	if len(kids) != 2 || kids[0] != (ast.PdfIndirectRef{ObjectNum: 7}) || parents[0] != (ast.PdfIndirectRef{ObjectNum: 5}) {
		t.Errorf("second Document /K = %v, parents %v, want its paragraph, then the new one", kids, parents)
	}
}

// TestFixContentArtifact_PlacesInDocumentBesideRootElements pins that a root
// holding a Document and paragraphs beside it gets a new paragraph inside the
// Document, at its end when the tagged text it follows sits in a paragraph
// after the Document, never as one more bare paragraph under the root (ISO
// 14289-2, 8.2.5.2).
func TestFixContentArtifact_PlacesInDocumentBesideRootElements(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body := "/P <</MCID 0>> BDC BT /F1 12 Tf 72 600 Td (In the Document) Tj ET EMC" +
		" /P <</MCID 1>> BDC BT /F1 12 Tf 72 500 Td (Beside the Document) Tj ET EMC" +
		" BT /F1 12 Tf 72 400 Td (Left untagged) Tj ET"
	doc, alloc := newTestDoc(t, buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> >>",
		"<< /Type /Pages /Kids [7 0 R] /Count 1 >>",
		"<< /Type /StructTreeRoot /K [4 0 R 6 0 R] /ParentTree << /Nums [0 [5 0 R 6 0 R]] >> /ParentTreeNextKey 1 >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [5 0 R] >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 7 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 3 0 R /Pg 7 0 R /K 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 8 0 R"+
			" /Resources << /Font << /F1 9 0 R >> >> /StructParents 0 >>",
		"<< /Length "+strconv.Itoa(len(body))+" >>\nstream\n"+body+"\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
	if _, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-2"); err != nil {
		t.Fatalf("fixContentArtifact: %v", err)
	}
	if rootKids, _ := elemKids(ctx, t, doc, alloc, 3, 2); len(rootKids) != 2 {
		t.Errorf("root /K = %v, want the Document and the paragraph beside it alone", rootKids)
	}
	kids, parents := elemKids(ctx, t, doc, alloc, 4, 1)
	if len(kids) != 2 || kids[0] != (ast.PdfIndirectRef{ObjectNum: 5}) || parents[0] != (ast.PdfIndirectRef{ObjectNum: 4}) {
		t.Errorf("Document /K = %v, parents %v, want its paragraph, then the new one", kids, parents)
	}
}
