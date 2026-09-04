package paddleocr

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"
)

// DefaultPollInterval is the interval between job status polls.
const DefaultPollInterval = 5 * time.Second

// DefaultHTTPTimeout bounds every HTTP request made by the client.
const DefaultHTTPTimeout = 120 * time.Second

// MaxFileUploadSize is the maximum allowed size of a local file submitted via
// Submit. Bigger files are rejected before any request is sent.
const MaxFileUploadSize = 50 << 20 // 50 MiB

// Provider identifies the OCR service a Client talks to.
type Provider string

const (
	// ProviderPaddleOCR is the official PaddleOCR-VL async API
	// (https://paddleocr.aistudio-app.com).
	ProviderPaddleOCR Provider = "paddleocr"

	// ProviderBaidu is Baidu Cloud's document parsing (PaddleOCR-VL) API
	// (https://aip.baidubce.com/rest/2.0/brain/online/v2/paddle-vl-parser).
	ProviderBaidu Provider = "baidu"
)

// String implements fmt.Stringer.
func (p Provider) String() string { return string(p) }

// Client talks to one OCR service. Create one with NewClient by selecting the
// provider and passing the matching token — everything else (endpoint, model,
// request format) defaults to sensible values and can be tuned with options.
type Client struct {
	provider Provider
	token    string

	httpClient   *http.Client
	pollInterval time.Duration
	markdown     bool        // fetch the whole-document markdown (default true)
	retry        RetryConfig // retry policy for polls and result downloads

	aistudio aistudioConfig
	baidu    baiduConfig
}

// NewClient creates a Client for the given provider.
//
// The token is the credential issued by the matching console:
//
//   - ProviderPaddleOCR: an AI Studio access token;
//   - ProviderBaidu: the permanent token issued by the Baidu console
//     (sent as a standard Bearer credential).
//
// Options are applied in order and must match the provider (passing an
// aistudio-only option to a Baidu client returns an error).
func NewClient(provider Provider, token string, opts ...Option) (*Client, error) {
	if provider != ProviderPaddleOCR && provider != ProviderBaidu {
		return nil, fmt.Errorf("paddleocr: unknown provider %q", provider)
	}
	if token == "" {
		return nil, fmt.Errorf("paddleocr: token must not be empty")
	}
	c := &Client{
		provider:     provider,
		token:        token,
		httpClient:   &http.Client{Timeout: DefaultHTTPTimeout},
		pollInterval: DefaultPollInterval,
		markdown:     true,
		retry:        DefaultRetryConfig(),
		aistudio:     defaultAIStudioConfig(),
		baidu:        defaultBaiduConfig(),
	}
	for _, opt := range opts {
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Option customizes a Client at construction time. Options are
// provider-scoped: using an option meant for a different provider than the
// client's returns an error.
type Option func(*Client) error

// WithHTTPClient overrides the HTTP client used for all requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) error {
		if hc == nil {
			return fmt.Errorf("paddleocr: http client must not be nil")
		}
		c.httpClient = hc
		return nil
	}
}

// WithPollInterval overrides the job polling interval (DefaultPollInterval by
// default).
func WithPollInterval(d time.Duration) Option {
	return func(c *Client) error {
		if d <= 0 {
			return fmt.Errorf("paddleocr: poll interval must be positive, got %v", d)
		}
		c.pollInterval = d
		return nil
	}
}

// WithMarkdown controls whether the whole-document markdown is fetched and
// put into Result.Markdown. Enabled by default. For ProviderBaidu the
// markdown is a separate download (markdown_url), so disabling it saves one
// request when the caller only needs Result.JSON.
func WithMarkdown(on bool) Option {
	return func(c *Client) error {
		c.markdown = on
		return nil
	}
}

// SubmitOption customizes a single job submission. SubmitOptions are
// provider-scoped: using one meant for a different provider than the client's
// returns an error.
type SubmitOption func(*submitConfig) error

type submitConfig struct {
	provider Provider

	defaultPayload OptionalPayload // aistudio: client defaults, cloned on WithPayloadFunc
	payload        OptionalPayload // aistudio
	payloadSet     bool            // aistudio

	fileName string // baidu, override the file_name sent to the service
}

// Submit submits a file for OCR and returns the created Job. fileOrURL is
// either a local file path or an http(s) URL; the transport is chosen
// accordingly and adapted per provider.
//
// Local files must be smaller than MaxFileUploadSize (50 MiB); larger files
// are rejected before any request is sent. Remote URLs are not pre-checked.
//
// The caller is responsible for waiting on the returned Job via Job.Wait.
func (c *Client) Submit(ctx context.Context, fileOrURL string, opts ...SubmitOption) (*Job, error) {
	cfg := submitConfig{
		provider:       c.provider,
		defaultPayload: c.aistudio.defaultPayload,
	}
	for _, opt := range opts {
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}

	var (
		taskID string
		err    error
	)
	if isHTTPURL(fileOrURL) {
		taskID, err = c.submitURL(ctx, fileOrURL, cfg)
	} else {
		if err := checkFileSize(fileOrURL); err != nil {
			return nil, err
		}
		taskID, err = c.submitFile(ctx, fileOrURL, cfg)
	}
	if err != nil {
		return nil, err
	}
	if taskID == "" {
		return nil, fmt.Errorf("paddleocr[%s]: service accepted the file but returned an empty task id", c.provider)
	}
	return &Job{ID: taskID, client: c}, nil
}

// checkFileSize rejects local files larger than MaxFileUploadSize. Stat
// errors are deliberately ignored here so the provider submit path can
// surface the more precise error (file not found, permission, ...).
func checkFileSize(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if info.Size() > MaxFileUploadSize {
		return fmt.Errorf("paddleocr: file %s is %d bytes, which exceeds the %d-byte upload limit",
			path, info.Size(), MaxFileUploadSize)
	}
	return nil
}

func (c *Client) submitFile(ctx context.Context, path string, cfg submitConfig) (string, error) {
	switch c.provider {
	case ProviderPaddleOCR:
		return c.aistudioSubmitFile(ctx, path, cfg)
	case ProviderBaidu:
		return c.baiduSubmitFile(ctx, path, cfg)
	default:
		return "", fmt.Errorf("paddleocr: unsupported provider %q", c.provider)
	}
}

func (c *Client) submitURL(ctx context.Context, fileURL string, cfg submitConfig) (string, error) {
	switch c.provider {
	case ProviderPaddleOCR:
		return c.aistudioSubmitURL(ctx, fileURL, cfg)
	case ProviderBaidu:
		return c.baiduSubmitURL(ctx, fileURL, cfg)
	default:
		return "", fmt.Errorf("paddleocr: unsupported provider %q", c.provider)
	}
}

// effectivePayload returns the OptionalPayload used for an aistudio
// submission: the per-submission override when set, the client default
// otherwise.
func (c *Client) effectivePayload(cfg submitConfig) OptionalPayload {
	if cfg.payloadSet {
		return cfg.payload
	}
	return cfg.defaultPayload
}

// isHTTPURL reports whether s looks like an http(s) URL.
func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}
