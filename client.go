// Package paddleocr is a Go client for the PaddleOCR-VL async OCR API
// (https://paddleocr.aistudio-app.com/api/v2/ocr/jobs).
//
// Typical usage:
//
//	client := paddleocr.NewClient("your-api-key")
//
//	job, err := client.SubmitFile(ctx, "./doc.pdf")
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	result, err := job.Wait(ctx, paddleocr.WithProgress(func(s paddleocr.JobStatus) {
//		log.Printf("job state: %s", s.State)
//	}))
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Results are returned in memory; saving to disk is opt-in and the
//	// destination directory is chosen by the caller.
//	if err := result.SaveTo(ctx, "./output"); err != nil {
//		log.Fatal(err)
//	}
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
	"time"
)

const (
	// DefaultJobURL is the OCR jobs API endpoint.
	DefaultJobURL = "https://paddleocr.aistudio-app.com/api/v2/ocr/jobs"
	// DefaultModel is the model used when none is configured.
	DefaultModel = "PaddleOCR-VL-1.6"
	// DefaultPollInterval is the interval between job status polls.
	DefaultPollInterval = 5 * time.Second
	// DefaultHTTPTimeout bounds every HTTP request made by the client.
	DefaultHTTPTimeout = 120 * time.Second
)

// Client talks to the PaddleOCR async OCR API.
type Client struct {
	token          string
	jobURL         string
	model          string
	pollInterval   time.Duration
	httpClient     *http.Client
	defaultPayload OptionalPayload
}

// NewClient creates a Client with the given API key (token) and default
// configuration. Use the With* options to override individual settings.
//
//	client := paddleocr.NewClient("your-api-key",
//	    paddleocr.WithJobURL("https://.../ocr/jobs"),
//	    paddleocr.WithModel("PaddleOCR-VL-1.6"),
//	)
func NewClient(token string, opts ...Option) *Client {
	c := &Client{
		token:          token,
		jobURL:         DefaultJobURL,
		model:          DefaultModel,
		pollInterval:   DefaultPollInterval,
		httpClient:     &http.Client{Timeout: DefaultHTTPTimeout},
		defaultPayload: DefaultOptionalPayload(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Option customizes a Client at construction time.
type Option func(*Client)

// WithJobURL overrides the OCR jobs API endpoint (DefaultJobURL by default).
func WithJobURL(url string) Option {
	return func(c *Client) { c.jobURL = url }
}

// WithModel overrides the model name (DefaultModel by default).
func WithModel(model string) Option {
	return func(c *Client) { c.model = model }
}

// WithPollInterval overrides the job polling interval (DefaultPollInterval by
// default).
func WithPollInterval(d time.Duration) Option {
	return func(c *Client) { c.pollInterval = d }
}

// WithHTTPClient overrides the HTTP client used for all requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) { c.httpClient = hc }
}

// WithDefaultPayload replaces the default request parameters used for every
// submission. Defaults to DefaultOptionalPayload.
func WithDefaultPayload(p OptionalPayload) Option {
	return func(c *Client) { c.defaultPayload = p }
}

// SubmitOption customizes a single job submission.
type SubmitOption func(*submitConfig)

type submitConfig struct {
	payload     OptionalPayload
	hasOverride bool
}

// WithPayloadFunc lets the caller tweak a copy of the client's default request
// parameters for this submission only. The client defaults are never mutated.
//
//	job, err := client.SubmitFile(ctx, "./doc.pdf",
//	    paddleocr.WithPayloadFunc(func(p *paddleocr.OptionalPayload) {
//	        p.UseSealRecognition = false
//	        p.Temperature = 0.5
//	    }),
//	)
func WithPayloadFunc(f func(*OptionalPayload)) SubmitOption {
	return func(cfg *submitConfig) {
		p := cfg.payload
		f(&p)
		cfg.payload = p
		cfg.hasOverride = true
	}
}

// WithPayload replaces the whole request parameter set for this submission.
func WithPayload(p OptionalPayload) SubmitOption {
	return func(cfg *submitConfig) {
		cfg.payload = p
		cfg.hasOverride = true
	}
}

func (c *Client) newSubmitConfig(opts []SubmitOption) submitConfig {
	cfg := submitConfig{payload: c.defaultPayload.Clone()}
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

// SubmitFile submits a local file for OCR and returns the created Job. The
// caller is responsible for waiting on it via Job.Wait.
func (c *Client) SubmitFile(ctx context.Context, filePath string, opts ...SubmitOption) (*Job, error) {
	f, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("file not found: %s", filePath)
		}
		return nil, err
	}
	defer f.Close()

	cfg := c.newSubmitConfig(opts)
	payloadJSON, err := json.Marshal(cfg.payload)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("model", c.model); err != nil {
		return nil, err
	}
	if err := w.WriteField("optionalPayload", string(payloadJSON)); err != nil {
		return nil, err
	}
	part, err := w.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, f); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.jobURL, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "bearer "+c.token)
	req.Header.Set("Content-Type", w.FormDataContentType())

	return c.submit(req)
}

// SubmitURL submits a remote file URL for OCR and returns the created Job.
func (c *Client) SubmitURL(ctx context.Context, fileURL string, opts ...SubmitOption) (*Job, error) {
	cfg := c.newSubmitConfig(opts)
	payload := map[string]interface{}{
		"fileUrl":         fileURL,
		"model":           c.model,
		"optionalPayload": cfg.payload,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.jobURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	return c.submit(req)
}

type submitResponse struct {
	Data struct {
		JobID string `json:"jobId"`
	} `json:"data"`
}

func (c *Client) submit(req *http.Request) (*Job, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("submit job failed: status %d, body: %s", resp.StatusCode, string(body))
	}

	var sr submitResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		return nil, fmt.Errorf("parse submit response: %w, body: %s", err, string(body))
	}
	if sr.Data.JobID == "" {
		return nil, fmt.Errorf("job id missing in response: %s", string(body))
	}
	return &Job{ID: sr.Data.JobID, client: c}, nil
}

// DownloadImage downloads a result image URL into memory. The caller decides
// what to do with the bytes (the library never writes to disk implicitly).
func (c *Client) DownloadImage(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download image %s failed: status %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}
