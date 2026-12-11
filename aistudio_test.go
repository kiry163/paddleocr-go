package paddleocr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewClientValidation(t *testing.T) {
	if _, err := NewClient("nope", "tok"); err == nil {
		t.Fatal("expected error for unknown provider")
	}
	if _, err := NewClient(ProviderBaidu, ""); err == nil {
		t.Fatal("expected error for empty token")
	}
	// wrong-provider options must fail
	if _, err := NewClient(ProviderBaidu, "tok", WithDefaultPayload(OptionalPayload{})); err == nil {
		t.Fatal("expected error: WithDefaultPayload on baidu client")
	}
	if _, err := NewClient(ProviderPaddleOCR, "tok", WithBaiduParams(BaiduParams{})); err == nil {
		t.Fatal("expected error: WithBaiduParams on paddleocr client")
	}
}

func TestAIStudioSubmitURL(t *testing.T) {
	var (
		auth, ct string
		got      struct {
			FileURL         string          `json:"fileUrl"`
			Model           string          `json:"model"`
			OptionalPayload OptionalPayload `json:"optionalPayload"`
		}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		ct = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("unmarshal body: %v", err)
		}
		fmt.Fprint(w, `{"code":0,"msg":"Success","data":{"jobId":"job-123"}}`)
	}))
	defer srv.Close()

	c, err := NewClient(ProviderPaddleOCR, "test-token",
		withAIStudioJobURL(srv.URL+"/jobs"),
		WithPollInterval(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	if auth != "bearer test-token" {
		t.Errorf("authorization = %q", auth)
	}
	if !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content-type = %q", ct)
	}
	if got.FileURL != "https://example.com/doc.pdf" {
		t.Errorf("fileUrl = %q", got.FileURL)
	}
	if got.Model != DefaultModel {
		t.Errorf("model = %q, want %q", got.Model, DefaultModel)
	}
	if !got.OptionalPayload.UseLayoutDetection || got.OptionalPayload.Temperature != 0 {
		t.Errorf("defaults not sent: %+v", got.OptionalPayload)
	}
	if job.ID != "job-123" {
		t.Errorf("job id = %q", job.ID)
	}
}

func TestAIStudioSubmitFile(t *testing.T) {
	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "doc.pdf")
	if err := os.WriteFile(filePath, []byte("PDFDATA"), 0o644); err != nil {
		t.Fatal(err)
	}

	var fields = map[string]string{}
	var fileName, fileContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("not multipart: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Error(err)
				break
			}
			b, _ := io.ReadAll(part)
			switch part.FormName() {
			case "model", "optionalPayload":
				fields[part.FormName()] = string(b)
			case "file":
				fileName = part.FileName()
				fileContent = string(b)
			}
		}
		fmt.Fprint(w, `{"code":0,"msg":"Success","data":{"jobId":"job-456"}}`)
	}))
	defer srv.Close()

	c, err := NewClient(ProviderPaddleOCR, "test-token",
		withAIStudioJobURL(srv.URL+"/jobs"),
		WithPollInterval(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	job, err := c.Submit(context.Background(), filePath)
	if err != nil {
		t.Fatal(err)
	}

	if fields["model"] != DefaultModel {
		t.Errorf("model field = %q", fields["model"])
	}
	var payload OptionalPayload
	if err := json.Unmarshal([]byte(fields["optionalPayload"]), &payload); err != nil {
		t.Errorf("optionalPayload invalid: %v", err)
	} else if !payload.MergeTables {
		t.Errorf("defaults not sent: %+v", payload)
	}
	if fileName != "doc.pdf" || fileContent != "PDFDATA" {
		t.Errorf("file part = (%q, %q)", fileName, fileContent)
	}
	if job.ID != "job-456" {
		t.Errorf("job id = %q", job.ID)
	}
}

func TestAIStudioSubmitFileNotFound(t *testing.T) {
	c, _ := NewClient(ProviderPaddleOCR, "tok", withAIStudioJobURL("http://127.0.0.1:1"))
	if _, err := c.Submit(context.Background(), filepath.Join(t.TempDir(), "nope.pdf")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestAIStudioPayloadOverride(t *testing.T) {
	var received OptionalPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OptionalPayload OptionalPayload `json:"optionalPayload"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		received = req.OptionalPayload
		fmt.Fprint(w, `{"code":0,"msg":"Success","data":{"jobId":"job-1"}}`)
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderPaddleOCR, "tok", withAIStudioJobURL(srv.URL+"/jobs"))
	_, err := c.Submit(context.Background(), "https://example.com/doc.pdf",
		WithPayloadFunc(func(p *OptionalPayload) {
			p.UseSealRecognition = false
			p.Temperature = 0.5
		}))
	if err != nil {
		t.Fatal(err)
	}
	if received.UseSealRecognition != false || received.Temperature != 0.5 {
		t.Errorf("override not applied: %+v", received)
	}
	if !received.UseLayoutDetection {
		t.Errorf("untouched defaults changed: %+v", received)
	}

	// wrong-provider submit option must fail before any request
	c2, _ := NewClient(ProviderBaidu, "tok")
	if _, err := c2.Submit(context.Background(), "https://example.com/doc.pdf", WithPayload(OptionalPayload{})); err == nil {
		t.Fatal("expected error: WithPayload on baidu submit")
	}
}

// TestAIStudioWaitResult exercises the full submit -> poll -> fetch flow and
// verifies Result normalization (pages/blocks/markdown) plus the JSONL ->
// JSON array conversion of Result.JSON.
func TestAIStudioWaitResult(t *testing.T) {
	var polls int32
	var srv *httptest.Server

	jsonl := `{"result":{"layoutParsingResults":[` +
		`{"markdown":{"text":"# Page One\n","images":{"imgs/img_in_image_box_10_20_110_120.jpg":"https://img/1.png"}},` +
		`"outputImages":{"p0":"https://img/2.png"},"inputImage":"https://in/0.jpg",` +
		`"prunedResult":{"width":1000,"height":1400,"parsing_res_list":[{"block_label":"doc_title","block_content":"Page One","block_bbox":[10,10,500,80]},` +
		`{"block_label":"text","block_content":"hello world","block_bbox":[10,100,500,200]},` +
		`{"block_label":"image","block_content":"","block_bbox":[10,20,110,120]}]}},` +
		`{"markdown":{"text":"| a | b |\n| - | - |\n","images":{}},` +
		`"prunedResult":{"width":1000,"height":1400,"parsing_res_list":[{"block_label":"table","block_content":"| a | b |\n| - | - |"}]}}` +
		`]}}` + "\n" +
		`{"result":{"layoutParsingResults":[` +
		`{"markdown":{"text":"# Page Two\n","images":{}},` +
		`"prunedResult":{"width":1000,"height":1400,"parsing_res_list":[{"block_label":"paragraph_title","block_content":"Intro"},` +
		`{"block_label":"custom_future_label","block_content":"passthrough"}]}}` +
		`]}}`

	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/jobs":
			fmt.Fprint(w, `{"code":0,"msg":"Success","data":{"jobId":"job-wait"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/jobs/job-wait":
			n := atomic.AddInt32(&polls, 1)
			switch n {
			case 1:
				fmt.Fprint(w, `{"code":0,"data":{"state":"pending"}}`)
			case 2:
				fmt.Fprint(w, `{"code":0,"data":{"state":"running","extractProgress":{"totalPages":3,"extractedPages":1,"startTime":"2024-01-01T00:00:00Z","endTime":"2024-01-01T00:01:00Z"}}}`)
			default:
				fmt.Fprintf(w, `{"code":0,"data":{"state":"done","extractProgress":{"totalPages":3,"extractedPages":3},"resultUrl":{"jsonUrl":"%s/result.jsonl"}}}`, srv.URL)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/result.jsonl":
			fmt.Fprint(w, jsonl)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(ProviderPaddleOCR, "test-token",
		withAIStudioJobURL(srv.URL+"/jobs"),
		WithPollInterval(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	var seen []JobState
	var progressTotal int
	result, err := job.Wait(context.Background(), WithProgress(func(s JobStatus) {
		seen = append(seen, s.State)
		progressTotal = s.TotalPages
	}))
	if err != nil {
		t.Fatal(err)
	}

	if len(seen) < 3 || seen[0] != StatePending || seen[1] != StateProcessing || seen[len(seen)-1] != StateDone {
		t.Errorf("states = %v", seen)
	}
	if progressTotal != 3 {
		t.Errorf("progress total pages = %d, want 3", progressTotal)
	}

	// pages: 3 (2 from the first line, 1 from the second), flattened in order
	if len(result.Pages) != 3 {
		t.Fatalf("pages = %d, want 3", len(result.Pages))
	}
	p0 := result.Pages[0]
	if p0.PageNum != 0 || p0.Width != 1000 || p0.Height != 1400 || len(p0.Blocks) != 3 {
		t.Fatalf("page0 = %+v", p0)
	}
	if p0.Blocks[0] != (Block{Label: BlockLabelDocTitle, Content: "Page One", BBox: [4]float64{10, 10, 500, 80}}) {
		t.Errorf("page0.blocks[0] = %+v", p0.Blocks[0])
	}
	if p0.Blocks[1] != (Block{Label: BlockLabelText, Content: "hello world", BBox: [4]float64{10, 100, 500, 200}}) {
		t.Errorf("page0.blocks[1] = %+v", p0.Blocks[1])
	}
	if p0.Blocks[2] != (Block{Label: BlockLabelImage, BBox: [4]float64{10, 20, 110, 120}, ImageURL: "https://img/1.png"}) {
		t.Errorf("page0.blocks[2] = %+v", p0.Blocks[2])
	}
	if len(result.Pages[1].Blocks) != 1 ||
		result.Pages[1].Blocks[0] != (Block{Label: BlockLabelTable, Content: "| a | b |\n| - | - |"}) {
		t.Errorf("page1 blocks = %+v", result.Pages[1].Blocks)
	}
	// unknown label passes through
	if p2b := result.Pages[2].Blocks; len(p2b) != 2 || p2b[1] != (Block{Label: "custom_future_label", Content: "passthrough"}) {
		t.Errorf("page2 blocks = %+v", result.Pages[2].Blocks)
	}

	// whole-document markdown: per-page markdown joined, trailing whitespace trimmed
	wantMD := "# Page One\n\n| a | b |\n| - | - |\n\n# Page Two"
	if result.Markdown != wantMD {
		t.Errorf("markdown = %q, want %q", result.Markdown, wantMD)
	}

	// Result.JSON is the JSONL converted to an array of raw lines (verbatim)
	var lines []json.RawMessage
	if err := json.Unmarshal(result.JSON, &lines); err != nil {
		t.Fatalf("Result.JSON not an array: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("Result.JSON lines = %d, want 2", len(lines))
	}
	var firstLine map[string]interface{}
	if err := json.Unmarshal(lines[0], &firstLine); err != nil {
		t.Fatal(err)
	}
	if _, ok := firstLine["result"]; !ok {
		t.Errorf("Result.JSON[0] missing result key")
	}

	// Provider and task id
	if result.Provider != ProviderPaddleOCR || result.TaskID != "job-wait" {
		t.Errorf("result identity = %v/%v", result.Provider, result.TaskID)
	}
}

func TestAIStudioWaitFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jobs":
			fmt.Fprint(w, `{"code":0,"data":{"jobId":"job-fail"}}`)
		case "/jobs/job-fail":
			fmt.Fprint(w, `{"code":0,"data":{"state":"failed","errorMsg":"model inference error"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderPaddleOCR, "tok", withAIStudioJobURL(srv.URL+"/jobs"),
		WithPollInterval(time.Millisecond))
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, err = job.Wait(context.Background())
	var jfe *JobFailedError
	if !errors.As(err, &jfe) {
		t.Fatalf("err = %v, want *JobFailedError", err)
	}
	if jfe.Msg != "model inference error" || jfe.TaskID != "job-fail" {
		t.Errorf("JobFailedError = %+v", jfe)
	}
}

func TestAIStudioWaitContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jobs":
			fmt.Fprint(w, `{"code":0,"data":{"jobId":"job-slow"}}`)
		default:
			fmt.Fprint(w, `{"code":0,"data":{"state":"pending"}}`)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderPaddleOCR, "tok", withAIStudioJobURL(srv.URL+"/jobs"),
		WithPollInterval(time.Millisecond))
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = job.Wait(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

func TestWithMarkdownDisabled(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			fmt.Fprint(w, `{"code":0,"data":{"jobId":"job-nomd"}}`)
		case strings.HasSuffix(r.URL.Path, "/jobs/job-nomd"):
			fmt.Fprintf(w, `{"code":0,"data":{"state":"done","resultUrl":{"jsonUrl":"%s/x.jsonl"}}}`, srv.URL)
		case strings.HasSuffix(r.URL.Path, "/x.jsonl"):
			fmt.Fprint(w, `{"result":{"layoutParsingResults":[{"markdown":{"text":"only md\n"},"prunedResult":{"parsing_res_list":[]}}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderPaddleOCR, "tok",
		withAIStudioJobURL(srv.URL+"/jobs"),
		WithPollInterval(time.Millisecond),
		WithMarkdown(false))
	job, _ := c.Submit(context.Background(), "https://example.com/doc.pdf")
	result, err := job.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Markdown != "" {
		t.Errorf("markdown = %q, want empty", result.Markdown)
	}
	if len(result.Pages) != 1 {
		t.Errorf("pages = %d, want 1", len(result.Pages))
	}
}
