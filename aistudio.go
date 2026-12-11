package paddleocr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// aiStudioImageKey matches the figure/image keys of markdown.images, e.g.
// "imgs/img_in_chart_box_769_360_996_525.jpg". The numbers are the provider
// page-image coordinates.
var aiStudioImageKey = regexp.MustCompile(`img_in_(image|chart|table)_box_(\d+)_(\d+)_(\d+)_(\d+)\.`)

// DefaultPaddleOCRJobURL is the jobs endpoint of the official PaddleOCR-VL
// async API (ProviderPaddleOCR).
const DefaultPaddleOCRJobURL = "https://paddleocr.aistudio-app.com/api/v2/ocr/jobs"

// DefaultModel is the model used by aistudio submissions when none is
// configured.
const DefaultModel = "PaddleOCR-VL-1.6"

// aistudioConfig holds the ProviderPaddleOCR specific settings. The endpoint
// and model are fixed by the provider defaults; the payload stays tunable.
type aistudioConfig struct {
	jobURL         string
	defaultPayload OptionalPayload
}

func defaultAIStudioConfig() aistudioConfig {
	return aistudioConfig{
		jobURL:         DefaultPaddleOCRJobURL,
		defaultPayload: DefaultOptionalPayload(),
	}
}

// withAIStudioJobURL overrides the jobs endpoint. Unexported: the endpoint is
// fixed to DefaultPaddleOCRJobURL; only tests point it elsewhere.
func withAIStudioJobURL(url string) Option {
	return func(c *Client) error {
		c.aistudio.jobURL = url
		return nil
	}
}

// WithDefaultPayload replaces the default request parameters used for every
// aistudio submission (DefaultOptionalPayload by default).
// ProviderPaddleOCR only.
func WithDefaultPayload(p OptionalPayload) Option {
	return func(c *Client) error {
		if c.provider != ProviderPaddleOCR {
			return errWrongProvider("WithDefaultPayload", ProviderPaddleOCR)
		}
		c.aistudio.defaultPayload = p
		return nil
	}
}

// WithPayload replaces the request parameters for a single submission.
// ProviderPaddleOCR only.
func WithPayload(p OptionalPayload) SubmitOption {
	return func(cfg *submitConfig) error {
		if cfg.provider != ProviderPaddleOCR {
			return errWrongProvider("WithPayload", ProviderPaddleOCR)
		}
		cfg.payload = p
		cfg.payloadSet = true
		return nil
	}
}

// WithPayloadFunc tweaks a copy of the client's default request parameters
// for this submission only; the client's defaults are never mutated.
// ProviderPaddleOCR only.
//
//	job, err := client.Submit(ctx, "./doc.pdf",
//	    paddleocr.WithPayloadFunc(func(p *paddleocr.OptionalPayload) {
//	        p.UseSealRecognition = false
//	    }),
//	)
func WithPayloadFunc(f func(*OptionalPayload)) SubmitOption {
	return func(cfg *submitConfig) error {
		if cfg.provider != ProviderPaddleOCR {
			return errWrongProvider("WithPayloadFunc", ProviderPaddleOCR)
		}
		if f == nil {
			return fmt.Errorf("paddleocr: WithPayloadFunc requires a non-nil function")
		}
		cfg.payload = cfg.defaultPayload.Clone()
		f(&cfg.payload)
		cfg.payloadSet = true
		return nil
	}
}

func (c *Client) aistudioSubmitFile(ctx context.Context, path string, cfg submitConfig) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("paddleocr: file not found: %s", path)
		}
		return "", err
	}
	defer f.Close()

	payloadJSON, err := json.Marshal(c.effectivePayload(cfg))
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("model", DefaultModel); err != nil {
		return "", err
	}
	if err := w.WriteField("optionalPayload", string(payloadJSON)); err != nil {
		return "", err
	}
	part, err := w.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(part, f); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}

	status, body, err := c.requestOnce(ctx, http.MethodPost, c.aistudio.jobURL,
		map[string]string{
			"Authorization": "bearer " + c.token,
			"Content-Type":  w.FormDataContentType(),
		}, buf.Bytes())
	if err != nil {
		return "", err
	}
	return c.parseAIStudioSubmit(status, body)
}

func (c *Client) aistudioSubmitURL(ctx context.Context, fileURL string, cfg submitConfig) (string, error) {
	payload := map[string]interface{}{
		"fileUrl":         fileURL,
		"model":           DefaultModel,
		"optionalPayload": c.effectivePayload(cfg),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	status, respBody, err := c.requestOnce(ctx, http.MethodPost, c.aistudio.jobURL,
		map[string]string{
			"Authorization": "bearer " + c.token,
			"Content-Type":  "application/json",
		}, body)
	if err != nil {
		return "", err
	}
	return c.parseAIStudioSubmit(status, respBody)
}

// parseAIStudioSubmit turns a job-submit response into a task id or a typed
// error. A non-200 status or a non-zero "code" both yield an *APIError.
func (c *Client) parseAIStudioSubmit(status int, body []byte) (string, error) {
	if status != http.StatusOK {
		return "", apiErrorFromBody(c.provider, "", status, body)
	}
	var sr struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
		Data struct {
			JobID string `json:"jobId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &sr); err != nil {
		return "", fmt.Errorf("paddleocr[%s]: parse submit response: %w, body: %s",
			c.provider, err, string(body))
	}
	if len(sr.Code) > 0 && string(sr.Code) != "null" && !isZeroJSONCode(sr.Code) {
		return "", &APIError{
			Provider: c.provider, Code: jsonString(sr.Code), Msg: sr.Msg,
			HTTPStatus: status, Body: body,
		}
	}
	if sr.Data.JobID == "" {
		return "", fmt.Errorf("paddleocr[%s]: job id missing in response: %s",
			c.provider, string(body))
	}
	return sr.Data.JobID, nil
}

func (c *Client) aistudioQuery(ctx context.Context, taskID string) (*queryOutcome, error) {
	status, body, err := c.request(ctx, http.MethodGet, c.aistudio.jobURL+"/"+taskID,
		map[string]string{"Authorization": "bearer " + c.token}, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, apiErrorFromBody(c.provider, taskID, status, body)
	}

	var qr struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
		Data struct {
			State    string `json:"state"`
			ErrorMsg string `json:"errorMsg"`
			Progress *struct {
				TotalPages     int    `json:"totalPages"`
				ExtractedPages int    `json:"extractedPages"`
				StartTime      string `json:"startTime"`
				EndTime        string `json:"endTime"`
			} `json:"extractProgress"`
			ResultURL *struct {
				JSONURL     string `json:"jsonUrl"`
				MarkdownURL string `json:"markdownUrl"`
			} `json:"resultUrl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &qr); err != nil {
		return nil, fmt.Errorf("paddleocr[%s]: parse job status response: %w, body: %s",
			c.provider, err, string(body))
	}
	if len(qr.Code) > 0 && string(qr.Code) != "null" && !isZeroJSONCode(qr.Code) {
		return nil, &APIError{
			Provider: c.provider, TaskID: taskID, Code: jsonString(qr.Code),
			Msg: qr.Msg, HTTPStatus: status, Body: body,
		}
	}

	oc := &queryOutcome{status: JobStatus{State: mapAIStudioState(qr.Data.State), ErrorMsg: qr.Data.ErrorMsg}}
	if p := qr.Data.Progress; p != nil {
		oc.status.TotalPages = p.TotalPages
		oc.status.ExtractedPages = p.ExtractedPages
		oc.status.StartTime = p.StartTime
		oc.status.EndTime = p.EndTime
	}
	if r := qr.Data.ResultURL; r != nil {
		oc.jsonURL = r.JSONURL
		oc.markdownURL = r.MarkdownURL
	}
	return oc, nil
}

func mapAIStudioState(s string) JobState {
	switch s {
	case "done":
		return StateDone
	case "pending":
		return StatePending
	case "running":
		return StateProcessing
	case "failed":
		return StateFailed
	default:
		return JobState(s)
	}
}

// aistudioFetch downloads the result JSONL, converts it to a JSON array in
// Result.JSON, and normalizes every layoutParsingResults element into a Page.
func (c *Client) aistudioFetch(ctx context.Context, taskID string, oc *queryOutcome) (*Result, error) {
	if oc.jsonURL == "" {
		return nil, fmt.Errorf("paddleocr[%s]: job %s done but resultUrl.jsonUrl is empty",
			c.provider, taskID)
	}
	content, err := c.download(ctx, oc.jsonURL)
	if err != nil {
		return nil, err
	}

	result := &Result{Provider: ProviderPaddleOCR, TaskID: taskID}
	wantMD := c.markdown

	var lines []json.RawMessage
	var mdParts []string
	pageNum := 0
	for _, rawLine := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		line := json.RawMessage(trimmed)
		lines = append(lines, line)

		var entry struct {
			Result struct {
				LayoutParsingResults []json.RawMessage `json:"layoutParsingResults"`
			} `json:"result"`
		}
		if err := json.Unmarshal(line, &entry); err != nil {
			continue // keep the line in Result.JSON, skip page normalization
		}
		for _, lpr := range entry.Result.LayoutParsingResults {
			page, md := aistudioPageFromLPR(lpr, pageNum)
			pageNum++
			result.Pages = append(result.Pages, page)
			if wantMD && md != "" {
				mdParts = append(mdParts, md)
			}
		}
	}

	result.JSON = marshalJSON(lines)
	if wantMD {
		result.Markdown = joinMarkdownParts(mdParts)
	}
	return result, nil
}

// aistudioPageFromLPR normalizes one layoutParsingResults element (one page
// of the aistudio JSONL) into a Page plus its raw markdown text. Geometry and
// per-figure image URLs are mirrored onto the blocks so callers do not have to
// parse the provider-specific raw JSON for them.
func aistudioPageFromLPR(raw json.RawMessage, pageNum int) (Page, string) {
	var lpr struct {
		Markdown struct {
			Text   string            `json:"text"`
			Images map[string]string `json:"images"`
		} `json:"markdown"`
		PrunedResult struct {
			Width          int `json:"width"`
			Height         int `json:"height"`
			ParsingResList []struct {
				Label   string    `json:"block_label"`
				Content string    `json:"block_content"`
				BBox    []float64 `json:"block_bbox"`
			} `json:"parsing_res_list"`
		} `json:"prunedResult"`
	}
	// A malformed page element still produces an empty Page; only the raw
	// Result.JSON is authoritative then.
	_ = json.Unmarshal(raw, &lpr)

	page := Page{
		PageNum: pageNum,
		Width:   lpr.PrunedResult.Width,
		Height:  lpr.PrunedResult.Height,
	}
	for _, b := range lpr.PrunedResult.ParsingResList {
		block := Block{Label: BlockLabel(b.Label), Content: b.Content}
		if len(b.BBox) == 4 {
			block.BBox = [4]float64{b.BBox[0], b.BBox[1], b.BBox[2], b.BBox[3]}
		}
		page.Blocks = append(page.Blocks, block)
	}
	applyAIStudioImages(&page, lpr.Markdown.Images)
	return page, lpr.Markdown.Text
}

// applyAIStudioImages attaches markdown.images URLs to the matching
// image/chart/table blocks by label + bbox.
func applyAIStudioImages(page *Page, images map[string]string) {
	for key, imageURL := range images {
		if strings.TrimSpace(imageURL) == "" {
			continue
		}
		match := aiStudioImageKey.FindStringSubmatch(key)
		if match == nil {
			continue
		}
		label := BlockLabel(match[1])
		bbox := [4]float64{
			parseCoordinate(match[2]), parseCoordinate(match[3]),
			parseCoordinate(match[4]), parseCoordinate(match[5]),
		}
		index := findBlockByLabelBBox(page.Blocks, label, bbox)
		if index < 0 {
			continue
		}
		if page.Blocks[index].ImageURL == "" {
			page.Blocks[index].ImageURL = imageURL
		}
		if page.Blocks[index].BBox == ([4]float64{}) {
			page.Blocks[index].BBox = bbox
		}
	}
}

func findBlockByLabelBBox(blocks []Block, label BlockLabel, bbox [4]float64) int {
	for i := range blocks {
		if blocks[i].Label == label && blocks[i].BBox == bbox {
			return i
		}
	}
	// Providers sometimes round coordinates; tolerate a small difference.
	for i := range blocks {
		if blocks[i].Label == label && nearBBox(blocks[i].BBox, bbox) {
			return i
		}
	}
	return -1
}

func nearBBox(a, b [4]float64) bool {
	const tolerance = 2.0
	for i := 0; i < 4; i++ {
		if a[i] < b[i]-tolerance || a[i] > b[i]+tolerance {
			return false
		}
	}
	return true
}

func parseCoordinate(raw string) float64 {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return value
}
