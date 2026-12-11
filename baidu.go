package paddleocr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// DefaultBaiduBaseURL is the base URL of the Baidu Cloud document parsing
// (PaddleOCR-VL) API. Submitting posts to <base>/task, status queries to
// <base>/task/query.
const DefaultBaiduBaseURL = "https://aip.baidubce.com/rest/2.0/brain/online/v2/paddle-vl-parser"

// baiduConfig holds the ProviderBaidu specific settings.
type baiduConfig struct {
	baseURL  string
	params   BaiduParams
	fileName string // optional default file_name override
}

func defaultBaiduConfig() baiduConfig {
	return baiduConfig{baseURL: DefaultBaiduBaseURL}
}

// withBaiduBaseURL overrides the Baidu API base URL. Unexported: the endpoint
// is fixed to DefaultBaiduBaseURL; only tests point it elsewhere.
func withBaiduBaseURL(baseURL string) Option {
	return func(c *Client) error {
		c.baidu.baseURL = baseURL
		return nil
	}
}

// BaiduParams mirrors the optional request flags of the Baidu document
// parsing API. Pointer fields are sent to the service only when set, so nil
// keeps the service-side default.
type BaiduParams struct {
	AnalysisChart   *bool  `json:"analysis_chart"`    // parse charts (service default: off)
	MergeTables     *bool  `json:"merge_tables"`      // merge cross-page tables
	RelevelTitles   *bool  `json:"relevel_titles"`    // level paragraph titles
	RecognizeSeal   *bool  `json:"recognize_seal"`    // recognize seal content
	ReturnSpanBoxes *bool  `json:"return_span_boxes"` // return line coordinates
	EraseSeal       *bool  `json:"erase_seal"`        // erase seals (default false)
	EraseWatermark  *bool  `json:"erase_watermark"`   // erase watermarks (default false)
	Unwarp          *bool  `json:"unwarp"`            // unwarp skewed images (default false)
	AngleAdjust     *bool  `json:"angle_adjust"`      // orientation adjust (default true)
	AngleMode       string `json:"angle_mode"`        // "direction" or "arbitrary"; empty = not sent
}

// Bool returns a pointer to v for use in BaiduParams.
func Bool(v bool) *bool { return &v }

// WithBaiduParams sets the optional request flags for every Baidu submission.
// ProviderBaidu only.
func WithBaiduParams(p BaiduParams) Option {
	return func(c *Client) error {
		if c.provider != ProviderBaidu {
			return errWrongProvider("WithBaiduParams", ProviderBaidu)
		}
		c.baidu.params = p
		return nil
	}
}

// WithBaiduFileName overrides the file_name sent to the Baidu service for
// every submission. The service needs a file name with the correct extension;
// for local files and normal URLs it is inferred automatically, so this is
// only needed for unusual URLs (no filename in the path).
// ProviderBaidu only.
func WithBaiduFileName(name string) Option {
	return func(c *Client) error {
		if c.provider != ProviderBaidu {
			return errWrongProvider("WithBaiduFileName", ProviderBaidu)
		}
		c.baidu.fileName = name
		return nil
	}
}

// WithFileName overrides the file_name for a single Baidu submission.
// ProviderBaidu only.
func WithFileName(name string) SubmitOption {
	return func(cfg *submitConfig) error {
		if cfg.provider != ProviderBaidu {
			return errWrongProvider("WithFileName", ProviderBaidu)
		}
		cfg.fileName = name
		return nil
	}
}

func (c *Client) baiduSubmitFile(ctx context.Context, path string, cfg submitConfig) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("paddleocr: file not found: %s", path)
		}
		return "", err
	}
	form := c.baiduForm(cfg)
	form.Set("file_name", c.baiduFileName(cfg, filepath.Base(path)))
	form.Set("file_data", base64.StdEncoding.EncodeToString(data))
	return c.baiduSubmit(ctx, form)
}

func (c *Client) baiduSubmitURL(ctx context.Context, fileURL string, cfg submitConfig) (string, error) {
	name := c.baiduFileName(cfg, fileNameFromURL(fileURL))
	if name == "" {
		return "", fmt.Errorf("paddleocr[baidu]: could not infer a file name with extension from %q; pass one via WithFileName", fileURL)
	}
	form := c.baiduForm(cfg)
	form.Set("file_name", name)
	form.Set("file_url", fileURL)
	return c.baiduSubmit(ctx, form)
}

// baiduFileName resolves the file_name for a submission: per-submission
// override first, client default second, inferred fallback last.
func (c *Client) baiduFileName(cfg submitConfig, fallback string) string {
	if cfg.fileName != "" {
		return cfg.fileName
	}
	if c.baidu.fileName != "" {
		return c.baidu.fileName
	}
	return fallback
}

// baiduForm builds the form values for a submission: the optional params that
// are explicitly set.
func (c *Client) baiduForm(cfg submitConfig) url.Values {
	params := c.baidu.params
	form := url.Values{}
	addBool := func(name string, v *bool) {
		if v != nil {
			form.Set(name, strconvBool(*v))
		}
	}
	addBool("analysis_chart", params.AnalysisChart)
	addBool("merge_tables", params.MergeTables)
	addBool("relevel_titles", params.RelevelTitles)
	addBool("recognize_seal", params.RecognizeSeal)
	addBool("return_span_boxes", params.ReturnSpanBoxes)
	addBool("erase_seal", params.EraseSeal)
	addBool("erase_watermark", params.EraseWatermark)
	addBool("unwarp", params.Unwarp)
	addBool("angle_adjust", params.AngleAdjust)
	if params.AngleMode != "" {
		form.Set("angle_mode", params.AngleMode)
	}
	return form
}

// strconvBool renders a bool the way the Baidu service expects.
func strconvBool(v bool) string {
	if v {
		return "True"
	}
	return "False"
}

func (c *Client) baiduSubmit(ctx context.Context, form url.Values) (string, error) {
	body := form.Encode()
	status, respBody, err := c.requestOnce(ctx, http.MethodPost, c.baidu.baseURL+"/task",
		map[string]string{
			"Authorization": "Bearer " + c.token,
			"Content-Type":  "application/x-www-form-urlencoded",
		}, []byte(body))
	if err != nil {
		return "", err
	}
	res, err := c.parseBaiduEnvelope(status, respBody, "")
	if err != nil {
		return "", err
	}
	return fieldString(res, "task_id"), nil
}

// baiduEnvelope is the shared response shape of the Baidu task endpoints.
type baiduEnvelope struct {
	ErrorCode json.RawMessage `json:"error_code"`
	ErrorMsg  string          `json:"error_msg"`
	LogID     string          `json:"log_id"`
	Result    json.RawMessage `json:"result"`
}

// parseBaiduEnvelope validates the shared envelope and hands back the decoded
// result object. A non-zero error_code yields an *APIError (Baidu reports API
// failures with HTTP 200 plus a non-zero error_code in the body).
func (c *Client) parseBaiduEnvelope(status int, body []byte, taskID string) (map[string]json.RawMessage, error) {
	var env baiduEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("paddleocr[baidu]: parse response: %w, body: %s", err, string(body))
	}
	if len(env.ErrorCode) > 0 && string(env.ErrorCode) != "null" && !isZeroJSONCode(env.ErrorCode) {
		return nil, &APIError{
			Provider: ProviderBaidu, TaskID: taskID,
			Code: jsonString(env.ErrorCode), Msg: env.ErrorMsg,
			HTTPStatus: status, LogID: env.LogID, Body: body,
		}
	}
	if status != http.StatusOK {
		// defensive: non-200 with a zero code is still an error
		return nil, &APIError{
			Provider: ProviderBaidu, TaskID: taskID, Code: fmt.Sprintf("%d", status),
			Msg: env.ErrorMsg, HTTPStatus: status, Body: body,
		}
	}
	res := map[string]json.RawMessage{}
	if len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, &res); err != nil {
			return nil, fmt.Errorf("paddleocr[baidu]: parse result: %w, body: %s", err, string(body))
		}
	}
	return res, nil
}

func (c *Client) baiduQuery(ctx context.Context, taskID string) (*queryOutcome, error) {
	form := url.Values{"task_id": {taskID}}
	status, body, err := c.request(ctx, http.MethodPost, c.baidu.baseURL+"/task/query",
		map[string]string{
			"Authorization": "Bearer " + c.token,
			"Content-Type":  "application/x-www-form-urlencoded",
		}, []byte(form.Encode()))
	if err != nil {
		return nil, err
	}
	res, err := c.parseBaiduEnvelope(status, body, taskID)
	if err != nil {
		return nil, err
	}
	oc := &queryOutcome{status: JobStatus{}}
	if raw, ok := res["status"]; ok {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			oc.status.State = mapBaiduState(s)
		}
	}
	oc.status.ErrorMsg = fieldString(res, "task_error")
	oc.markdownURL = fieldString(res, "markdown_url")
	oc.jsonURL = fieldString(res, "parse_result_url")
	return oc, nil
}

// mapBaiduState normalizes the status the Baidu service reports. The docs
// describe pending/processing/success/failed, but the live service also
// reports running/done; both spellings are accepted.
func mapBaiduState(s string) JobState {
	switch s {
	case "success", "done":
		return StateDone
	case "pending":
		return StatePending
	case "processing", "running":
		return StateProcessing
	case "failed":
		return StateFailed
	default:
		return JobState(s)
	}
}

// baiduFetch downloads the parse_result JSON (kept verbatim in Result.JSON)
// and normalizes every page into a Page of blocks.
func (c *Client) baiduFetch(ctx context.Context, taskID string, oc *queryOutcome) (*Result, error) {
	if oc.jsonURL == "" {
		return nil, fmt.Errorf("paddleocr[baidu]: job %s done but parse_result_url is empty", taskID)
	}
	content, err := c.download(ctx, oc.jsonURL)
	if err != nil {
		return nil, err
	}

	var doc struct {
		Pages []struct {
			PageNum int `json:"page_num"`
			Width   int `json:"width"`
			Height  int `json:"height"`
			Layouts []struct {
				LayoutID   string    `json:"layout_id"`
				Type       string    `json:"type"`
				Text       string    `json:"text"`
				BBox       []float64 `json:"bbox"`
				LayoutBBox []float64 `json:"layout_bbox"`
			} `json:"layouts"`
			Images []struct {
				LayoutID string `json:"layout_id"`
				DataURL  string `json:"data_url"`
			} `json:"images"`
			Tables []struct {
				LayoutID string `json:"layout_id"`
				Markdown string `json:"markdown"`
			} `json:"tables"`
		} `json:"pages"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("paddleocr[baidu]: parse parse_result payload: %w", err)
	}

	result := &Result{
		Provider: ProviderBaidu,
		TaskID:   taskID,
		JSON:     json.RawMessage(content),
	}
	for i := range doc.Pages {
		p := doc.Pages[i]
		page := Page{PageNum: p.PageNum, Width: p.Width, Height: p.Height}
		imagesByLayout := make(map[string]string, len(p.Images))
		for _, image := range p.Images {
			if strings.TrimSpace(image.DataURL) != "" {
				imagesByLayout[image.LayoutID] = image.DataURL
			}
		}
		tablesByLayout := make(map[string]string, len(p.Tables))
		for _, table := range p.Tables {
			if strings.TrimSpace(table.Markdown) != "" {
				tablesByLayout[table.LayoutID] = table.Markdown
			}
		}
		for _, l := range p.Layouts {
			label := BlockLabel(l.Type)
			block := Block{
				Label:    label,
				Content:  l.Text,
				LayoutID: l.LayoutID,
			}
			bbox := l.BBox
			if len(bbox) != 4 {
				bbox = l.LayoutBBox
			}
			if len(bbox) == 4 {
				block.BBox = [4]float64{bbox[0], bbox[1], bbox[2], bbox[3]}
			}
			if imageURL := imagesByLayout[l.LayoutID]; imageURL != "" {
				block.ImageURL = imageURL
			}
			if label == BlockLabelTable && block.Content == "" {
				block.Content = tablesByLayout[l.LayoutID]
			}
			page.Blocks = append(page.Blocks, block)
		}
		result.Pages = append(result.Pages, page)
	}
	if c.markdown && oc.markdownURL != "" {
		md, err := c.download(ctx, oc.markdownURL)
		if err != nil {
			return nil, err
		}
		result.Markdown = string(md)
	}
	return result, nil
}

func fieldString(m map[string]json.RawMessage, key string) string {
	raw, ok := m[key]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return strings.Trim(string(raw), `"`)
	}
	return s
}

// fileNameFromURL extracts a plausible file name (with extension) from an
// URL's path segment.
func fileNameFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if base == "" || base == "/" || base == "." {
		return ""
	}
	return base
}
