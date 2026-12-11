package paddleocr

// BlockLabel is the semantic type of an OCR block. The constants below cover
// the label vocabulary of the PP-DocLayoutV3 layout model used by PaddleOCR-VL
// on both supported services (AI Studio async API and Baidu Cloud document
// parsing). Unknown labels produced by a service pass through unmodified.
type BlockLabel string

// The PP-DocLayoutV3 block labels shared by both services. Baidu additionally
// reports "vertical_text" (vertical text lines), which is covered here too.
const (
	BlockLabelAbstract         BlockLabel = "abstract"
	BlockLabelAlgorithm        BlockLabel = "algorithm"
	BlockLabelAsideText        BlockLabel = "aside_text"
	BlockLabelChart            BlockLabel = "chart"
	BlockLabelContent          BlockLabel = "content"
	BlockLabelDisplayFormula   BlockLabel = "display_formula"
	BlockLabelDocTitle         BlockLabel = "doc_title"
	BlockLabelFigureTitle      BlockLabel = "figure_title"
	BlockLabelFooter           BlockLabel = "footer"
	BlockLabelFooterImage      BlockLabel = "footer_image"
	BlockLabelFootnote         BlockLabel = "footnote"
	BlockLabelFormulaNumber    BlockLabel = "formula_number"
	BlockLabelHeader           BlockLabel = "header"
	BlockLabelHeaderImage      BlockLabel = "header_image"
	BlockLabelImage            BlockLabel = "image"
	BlockLabelInlineFormula    BlockLabel = "inline_formula"
	BlockLabelNumber           BlockLabel = "number"
	BlockLabelParagraphTitle   BlockLabel = "paragraph_title"
	BlockLabelReference        BlockLabel = "reference"
	BlockLabelReferenceContent BlockLabel = "reference_content"
	BlockLabelSeal             BlockLabel = "seal"
	BlockLabelTable            BlockLabel = "table"
	BlockLabelText             BlockLabel = "text"
	BlockLabelVerticalText     BlockLabel = "vertical_text"
	BlockLabelVisionFootnote   BlockLabel = "vision_footnote"
)

// Block is a single parsed block of a page. Label and Content are the
// normalized text view; BBox/LayoutID/ImageURL mirror the provider details
// callers need to locate and reference non-text content.
type Block struct {
	// Label is the semantic type of the block (see the BlockLabel constants).
	Label BlockLabel `json:"block_label"`
	// Content is the text content of the block. For non-text blocks (image,
	// chart, ...) the services usually report no text.
	Content string `json:"block_content"`
	// BBox is the provider page-image rectangle [x0,y0,x1,y1]; zero when the
	// provider does not return geometry.
	BBox [4]float64 `json:"bbox,omitempty"`
	// LayoutID is the provider's layout id (Baidu); empty for PaddleOCR.
	LayoutID string `json:"layout_id,omitempty"`
	// ImageURL is the provider-rendered cropped image for an image/chart block.
	// Empty when the provider returned no image for this block.
	ImageURL string `json:"image_url,omitempty"`
}
