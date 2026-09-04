package paddleocr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// httpResponse is the outcome of a single HTTP attempt.
type httpResponse struct {
	status int
	header http.Header
	body   []byte
}

// roundTrip performs a single HTTP request with the given body. Callers never
// call this directly; use request or requestOnce, which wrap it with the
// retry policy.
func (c *Client) roundTrip(ctx context.Context, method, url string, headers map[string]string, body []byte) (*httpResponse, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &httpResponse{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

// request performs an HTTP request following the client's retry policy. It is
// used for idempotent requests: job status polls and result downloads.
func (c *Client) request(ctx context.Context, method, url string, headers map[string]string, body []byte) (int, []byte, error) {
	res, err := c.requestWithRetry(ctx, method, url, headers, body, c.retry)
	if err != nil {
		return 0, nil, err
	}
	return res.status, res.body, nil
}

// requestOnce performs exactly one HTTP attempt, with no retry. It is used
// for job submissions, which must never be retried automatically.
func (c *Client) requestOnce(ctx context.Context, method, url string, headers map[string]string, body []byte) (int, []byte, error) {
	res, err := c.roundTrip(ctx, method, url, headers, body)
	if err != nil {
		return 0, nil, err
	}
	return res.status, res.body, nil
}

// requestWithRetry runs roundTrip up to cfg.MaxAttempts times, retrying on
// transport errors and transient HTTP statuses (429, 5xx) with backoff.
func (c *Client) requestWithRetry(ctx context.Context, method, url string, headers map[string]string, body []byte, cfg RetryConfig) (*httpResponse, error) {
	attempts := cfg.MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := 1; attempt <= attempts; attempt++ {
		res, err := c.roundTrip(ctx, method, url, headers, body)
		switch {
		case err != nil && contextDone(ctx):
			return nil, err
		case err != nil && attempt == attempts:
			return nil, fmt.Errorf("paddleocr: request %s %s failed after %d attempts: %w",
				method, url, attempt, err)
		case err != nil:
			// transient transport error, retry below
		case !retryableHTTP(res.status) || attempt == attempts:
			return res, nil
		}

		delay := retryDelay(cfg, attempt, resHeader(res))
		if err := sleepCtx(ctx, delay); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("paddleocr: request %s %s exhausted all %d attempts", method, url, attempts)
}

// resHeader returns the headers of the last response, or nil when there was
// none (transport error).
func resHeader(res *httpResponse) http.Header {
	if res == nil {
		return nil
	}
	return res.header
}

// download fetches a result payload (JSONL / JSON / markdown) that the
// services hand out as plain, pre-signed URLs. No authorization header is
// added — the links are bearer-scoped already. Downloads are retried per the
// client's retry policy.
func (c *Client) download(ctx context.Context, url string) ([]byte, error) {
	status, body, err := c.request(ctx, http.MethodGet, url, nil, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, apiErrorFromBody(c.provider, "", status, body)
	}
	return body, nil
}

// marshalJSON encodes v unless it already is encoded JSON.
func marshalJSON(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return data
}
