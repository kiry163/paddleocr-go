package paddleocr

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Result is the parsed outcome of a finished OCR job, normalized across the
// two supported services (PaddleOCR official / Baidu Cloud).
//
// Three views are provided:
//
//   - Result.Markdown — the whole-document markdown text.
//   - Result.Pages — one entry per page carrying only the normalized
//     block-level view (label + content). Everything else is intentionally
//     left out; read it from Result.JSON when needed.
//   - Result.JSON — the provider's original result payload, untouched
//     (see the field docs below). The caller can parse whatever
//     provider-specific detail they need straight from this JSON.
type Result struct {
	// Provider is the service that produced this result.
	Provider Provider
	// TaskID is the job id reported by the service (aistudio "jobId" /
	// Baidu "task_id").
	TaskID string
	// Markdown is the whole-document markdown text. Empty when the markdown
	// fetch was disabled via WithMarkdown(false) or the service reported none.
	Markdown string
	// Pages holds one entry per page, in document order.
	Pages []Page
	// JSON is the raw provider payload:
	//
	//   - ProviderPaddleOCR: the result JSONL content converted to a JSON
	//     array, one element per original line, verbatim.
	//   - ProviderBaidu: the content of parse_result_url, verbatim.
	//
	// It is the authoritative source for any field that is not part of the
	// normalized Page view.
	JSON json.RawMessage
}

// Page is a single page of the result. It carries the normalized block-level
// view (see Block) plus the provider's page-image size when available.
type Page struct {
	// PageNum is the 0-based page index in document order. For Baidu it
	// matches the service-reported page_num.
	PageNum int
	// Width/Height are the provider page-image dimensions in pixels; zero when
	// the provider does not report them.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Blocks is the block-level view of the page in reading order.
	Blocks []Block
}

// joinMarkdownParts concatenates per-page markdown fragments into one clean
// whole-document markdown.
func joinMarkdownParts(parts []string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimRight(p, "\r\n\t ")
		if p == "" {
			continue
		}
		clean = append(clean, p)
	}
	return strings.Join(clean, "\n\n")
}

// jobFailedErrorf builds a *JobFailedError.
func jobFailedErrorf(provider Provider, taskID, msg string) error {
	return &JobFailedError{Provider: provider, TaskID: taskID, Msg: msg}
}

// isZeroJSONCode reports whether a raw JSON number/string is the integer 0
// (the "all good" error code used by the services).
func isZeroJSONCode(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	switch t := v.(type) {
	case float64:
		return t == 0
	case string:
		return strings.TrimSpace(t) == "0" || strings.TrimSpace(t) == ""
	}
	return false
}

// extractErrorFields pulls the error code and message out of an error body
// regardless of the field spelling the two services use.
func extractErrorFields(body []byte) (code, msg string) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return "", strings.TrimSpace(string(body))
	}
	for _, key := range []string{"code", "error_code", "errCode"} {
		if raw, ok := m[key]; ok && len(raw) > 0 && string(raw) != "null" {
			code = jsonString(raw)
			break
		}
	}
	for _, key := range []string{"msg", "error_msg", "errMsg", "message"} {
		if raw, ok := m[key]; ok && len(raw) > 0 && string(raw) != "null" {
			msg = jsonString(raw)
			break
		}
	}
	if msg == "" {
		if raw, ok := m["errorMsg"]; ok && len(raw) > 0 && string(raw) != "null" {
			msg = jsonString(raw)
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}
	return code, msg
}

// jsonString decodes a JSON string field, falling back to the raw text when
// the field is not a JSON string (e.g. a number).
func jsonString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return fmt.Sprintf("%s", raw)
}
