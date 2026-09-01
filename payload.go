package paddleocr

// OptionalPayload mirrors the tunable request parameters of the OCR API
// (the optionalPayload field of the job submission request).
//
// All fields map 1:1 to the JSON keys sent to the server; use
// DefaultOptionalPayload to obtain the reference defaults and tweak only the
// fields you care about.
type OptionalPayload struct {
	MarkdownIgnoreLabels      []string `json:"markdownIgnoreLabels"`
	UseDocOrientationClassify bool     `json:"useDocOrientationClassify"`
	UseDocUnwarping           bool     `json:"useDocUnwarping"`
	UseLayoutDetection        bool     `json:"useLayoutDetection"`
	UseChartRecognition       bool     `json:"useChartRecognition"`
	UseSealRecognition        bool     `json:"useSealRecognition"`
	UseOcrForImageBlock       bool     `json:"useOcrForImageBlock"`
	MergeTables               bool     `json:"mergeTables"`
	RelevelTitles             bool     `json:"relevelTitles"`
	LayoutShapeMode           string   `json:"layoutShapeMode"`
	PromptLabel               string   `json:"promptLabel"`
	RepetitionPenalty         float64  `json:"repetitionPenalty"`
	Temperature               float64  `json:"temperature"`
	TopP                      float64  `json:"topP"`
	MinPixels                 int      `json:"minPixels"`
	MaxPixels                 int      `json:"maxPixels"`
	LayoutNms                 bool     `json:"layoutNms"`
	RestructurePages          bool     `json:"restructurePages"`
}

// DefaultOptionalPayload returns the default request parameters, matching the
// reference Python client exactly.
func DefaultOptionalPayload() OptionalPayload {
	return OptionalPayload{
		MarkdownIgnoreLabels: []string{
			"header",
			"header_image",
			"footer",
			"footer_image",
			"number",
			"footnote",
			"aside_text",
		},
		UseDocOrientationClassify: false,
		UseDocUnwarping:           false,
		UseLayoutDetection:        true,
		UseChartRecognition:       false,
		UseSealRecognition:        true,
		UseOcrForImageBlock:       false,
		MergeTables:               true,
		RelevelTitles:             true,
		LayoutShapeMode:           "auto",
		PromptLabel:               "ocr",
		RepetitionPenalty:         1,
		Temperature:               0,
		TopP:                      1,
		MinPixels:                 147384,
		MaxPixels:                 2822400,
		LayoutNms:                 true,
		RestructurePages:          true,
	}
}

// Clone returns a deep copy of the payload. The client applies per-submission
// tweaks to a clone, so callers can never mutate the client's defaults.
func (p OptionalPayload) Clone() OptionalPayload {
	q := p
	q.MarkdownIgnoreLabels = append([]string(nil), p.MarkdownIgnoreLabels...)
	return q
}
