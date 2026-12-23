package models

import (
	"encoding/json"
	"testing"
)

// TestModels_EmptySchema asserts the JSON byte shape of a zero-value instance
// of each type. Any field rename, tag change, or `omitempty` regression will
// break one of these goldens.
func TestModels_EmptySchema(t *testing.T) {
	tests := []struct {
		name string
		v    any
		want string
	}{
		{
			"Page",
			Page{},
			`{"pageNumber":0,"width":0,"height":0,"rotate":0,"userUnit":0,"isLandscape":false,"mediaBox":[0,0,0,0],"cropBox":[0,0,0,0],"bleedBox":[0,0,0,0],"trimBox":[0,0,0,0],"artBox":[0,0,0,0]}`,
		},
		{
			"TextElement",
			TextElement{},
			`{"text":"","x":0,"y":0,"width":0,"fontSize":0,"mcid":0}`,
		},
		{
			"PageText",
			PageText{},
			`{"page":0,"text":""}`,
		},
		{
			"Bookmark",
			Bookmark{},
			`{"title":"","pageNumber":0}`,
		},
		{
			"FormField",
			FormField{},
			`{"name":"","value":""}`,
		},
		{
			"Annotation",
			Annotation{},
			`{"subtype":"","rect":[0,0,0,0]}`,
		},
		{
			"ImageMeta",
			ImageMeta{},
			`{"filename":"","width":0,"height":0,"colorSpace":"","bitsPerComponent":0}`,
		},
		{
			"MemoryPoolStats",
			MemoryPoolStats{},
			`{"held":0,"waits":0,"waited":0,"restarts":0,"refusals":0}`,
		},
		{
			"RenderReport",
			RenderReport{},
			`{"placeholderGlyphs":0,"unreadableGlyphs":0,"synthesizedAnnotations":0,"annotationsWithoutAppearance":0,"staleAppearances":0,"transparencyOverBudget":0,"coarseMasks":0,"reducedImages":0,"imagesOverBudget":0,"skipped":0}`,
		},
		{
			"UnreadablePage",
			UnreadablePage{},
			`{"objectNum":0,"reason":""}`,
		},
		{
			"SkippedContent",
			SkippedContent{},
			`{"page":0,"objectNum":0,"reason":""}`,
		},
		{
			"Unchecked",
			Unchecked{},
			`{"what":"","count":0}`,
		},
		{
			"CompactionReport",
			CompactionReport{},
			`{"imagesKept":null,"recompressionKept":null,"fontsLeftWhole":null,"fontsNotSubset":""}`,
		},
		{
			"FlattenedPage",
			FlattenedPage{},
			`{"page":0,"regions":0,"dpi":0,"coarseMasks":0,"rasterized":0,"keptText":0,"textUnderTransparency":0,"transparentText":0,"groupRemoved":false,"groupSpaceConverted":false,"groupSpaceUnconverted":false,"annotations":0,"emptiedAnnotations":0,"jpegImages":0,"overprinted":0,"reducedImages":0,"skippedImages":0}`,
		},
		{
			"RemediationReport",
			RemediationReport{},
			`{"fixed":null,"rolledBack":null,"fontRefusals":null,"unchecked":null}`,
		},
		{
			"Line",
			Line{},
			`{"x1":0,"y1":0,"x2":0,"y2":0}`,
		},
		{
			"Table",
			Table{},
			`{"rows":null,"bbox":[0,0,0,0]}`,
		},
		{
			"EmbeddedFile",
			EmbeddedFile{},
			`{"name":""}`,
		},
		{
			"Signature",
			Signature{},
			`{"fieldName":"","byteRange":[0,0,0,0],"contents":"","documentHash":""}`,
		},
		{
			"SignatureValidation",
			SignatureValidation{},
			`{"fieldName":"","hashValid":false,"certChainValid":false,"signerCN":"","issuer":"","notBefore":"","notAfter":"","timestampValid":false}`,
		},
		{
			"GeoTiePoint",
			GeoTiePoint{},
			`{"pdfX":0,"pdfY":0,"lat":0,"lon":0}`,
		},
		{
			"GeoData",
			GeoData{},
			`{"coordinateSystem":"","tiePoints":null,"bounds":[0,0,0,0]}`,
		},
		{
			"ScaleAxis",
			ScaleAxis{},
			`{"unit":"","conversionFactor":0,"decimals":0}`,
		},
		{
			"Measurement",
			Measurement{},
			`{"source":"","bbox":[0,0,0,0],"scaleX":{"unit":"","conversionFactor":0,"decimals":0},"scaleY":{"unit":"","conversionFactor":0,"decimals":0}}`,
		},
		{
			"Model3D",
			Model3D{},
			`{"name":"","subtype":""}`,
		},
		{
			"DSSInfo",
			DSSInfo{},
			`{"certCount":0,"crlCount":0,"ocspCount":0,"vriCount":0}`,
		},
		{
			"PronunciationLexicon",
			PronunciationLexicon{},
			`{"xml":""}`,
		},
		{
			"FormulaElement",
			FormulaElement{},
			`{"mathML":""}`,
		},
		{
			"LinearizationParams",
			LinearizationParams{},
			`{"fileLength":0,"hintStreamOffset":0,"hintStreamLength":0,"firstPageObjNum":0,"numPages":0,"firstPageEndOffset":0,"firstPageXRefOffset":0}`,
		},
		{
			"PageOffsetEntry",
			PageOffsetEntry{},
			`{"objCount":0,"pageLength":0,"contentStreamOffset":0}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.v)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(data) != tc.want {
				t.Errorf("schema drift:\n want: %s\n  got: %s", tc.want, data)
			}
		})
	}
}
