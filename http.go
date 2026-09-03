package paddleocr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// send performs an HTTP request and returns the status code and the full
// response body. Transport-level errors are returned as-is; the caller is
// responsible for turning non-success status codes into typed errors.
func (c *Client) send(ctx context.Context, method, url string, headers map[string]string, body io.Reader) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

// download fetches a result payload (JSONL / JSON / markdown) that the
// services hand out as plain, pre-signed URLs. No authorization header is
// added — the links are bearer-scoped already.
func (c *Client) download(ctx context.Context, url string) ([]byte, error) {
	status, body, err := c.send(ctx, http.MethodGet, url, nil, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, apiErrorFromBody(c.provider, "", status, body)
	}
	return body, nil
}

// queryOutcome carries everything a single status poll learned about a job,
// including the download URLs that appear once the job is done.
type queryOutcome struct {
	status      JobStatus
	jsonURL     string // aistudio: resultUrl.jsonUrl; Baidu: parse_result_url
	markdownURL string // aistudio: resultUrl.markdownUrl (informational); Baidu: markdown_url
}

// marshalJSON encodes v unless it already is encoded JSON.
func marshalJSON(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return data
}
