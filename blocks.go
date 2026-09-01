package paddleocr

// BlockLabel is the semantic type of an OCR block as reported by the layout
// model. The constants below cover the complete label vocabulary of the
// PP-DocLayoutV3 layout model used by PaddleOCR-VL.
type BlockLabel string

// The complete set of PP-DocLayoutV3 block labels (PaddleOCR-VL).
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
	BlockLabelVisionFootnote   BlockLabel = "vision_footnote"
)

// Block is the processed view of one parsed OCR block. It keeps only the two
// fields callers care about — the block label and its content — and drops the
// raw geometry/id fields (block_bbox, block_id, ...) of the API response.
type Block struct {
	// Label is the semantic type of the block (see the BlockLabel constants).
	Label BlockLabel `json:"block_label"`
	// Content is the parsed text content of the block.
	Content string `json:"block_content"`
}
