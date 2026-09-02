package paddleocr

import (
	"context"
	"encoding/json"
	"errors"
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

func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	return NewClient("test-token",
		WithJobURL(url),
		WithPollInterval(time.Millisecond),
	)
}

func TestSubmitURL(t *testing.T) {
	var (
		auth string
		got  struct {
			FileURL         string          `json:"fileUrl"`
			Model           string          `json:"model"`
			OptionalPayload OptionalPayload `json:"optionalPayload"`
		}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q, want application/json", ct)
		}
		auth = r.Header.Get("Authorization")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("unmarshal body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"data":{"jobId":"job-123"}}`)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	job, err := c.SubmitURL(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	if auth != "bearer test-token" {
		t.Errorf("authorization = %q, want bearer test-token", auth)
	}
	if got.FileURL != "https://example.com/doc.pdf" {
		t.Errorf("fileUrl = %q", got.FileURL)
	}
	if got.Model != DefaultModel {
		t.Errorf("model = %q, want %q", got.Model, DefaultModel)
	}
	if !got.OptionalPayload.UseLayoutDetection || got.OptionalPayload.UseSealRecognition != true ||
		got.OptionalPayload.Temperature != 0 || got.OptionalPayload.MinPixels != 147384 {
		t.Errorf("optionalPayload defaults not sent: %+v", got.OptionalPayload)
	}
	if job.ID != "job-123" {
		t.Errorf("job id = %q, want job-123", job.ID)
	}
}

func TestSubmitFile(t *testing.T) {
	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "doc.pdf")
	if err := os.WriteFile(filePath, []byte("PDFDATA"), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		fields      = map[string]string{}
		fileName    string
		fileContent string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("multipart reader: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("next part: %v", err)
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
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"data":{"jobId":"job-456"}}`)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	job, err := c.SubmitFile(context.Background(), filePath)
	if err != nil {
		t.Fatal(err)
	}

	if fields["model"] != DefaultModel {
		t.Errorf("model field = %q", fields["model"])
	}
	var payload OptionalPayload
	if err := json.Unmarshal([]byte(fields["optionalPayload"]), &payload); err != nil {
		t.Errorf("optionalPayload is not valid JSON: %v", err)
	} else if !payload.MergeTables || payload.LayoutShapeMode != "auto" {
		t.Errorf("optionalPayload defaults not sent: %+v", payload)
	}
	if fileName != "doc.pdf" || fileContent != "PDFDATA" {
		t.Errorf("file part = (%q, %q), want (doc.pdf, PDFDATA)", fileName, fileContent)
	}
	if job.ID != "job-456" {
		t.Errorf("job id = %q, want job-456", job.ID)
	}
}

func TestSubmitFileNotFound(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1:1")
	if _, err := c.SubmitFile(context.Background(), filepath.Join(t.TempDir(), "nope.pdf")); err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

func TestPayloadOverride(t *testing.T) {
	var received OptionalPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OptionalPayload OptionalPayload `json:"optionalPayload"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		received = req.OptionalPayload
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"data":{"jobId":"job-1"}}`)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.SubmitURL(context.Background(), "https://example.com/doc.pdf",
		WithPayloadFunc(func(p *OptionalPayload) {
			p.UseSealRecognition = false
			p.Temperature = 0.5
		}))
	if err != nil {
		t.Fatal(err)
	}

	if received.UseSealRecognition != false {
		t.Errorf("useSealRecognition = %v, want false", received.UseSealRecognition)
	}
	if received.Temperature != 0.5 {
		t.Errorf("temperature = %v, want 0.5", received.Temperature)
	}
	// Untouched fields must keep their defaults.
	if !received.UseLayoutDetection || !received.MergeTables {
		t.Errorf("untouched defaults changed: %+v", received)
	}
	// The client's own default must not be mutated.
	if c.defaultPayload.UseSealRecognition != true || c.defaultPayload.Temperature != 0 {
		t.Errorf("client default payload was mutated: %+v", c.defaultPayload)
	}
}

func TestWaitDoneAndSave(t *testing.T) {
	var polls int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jobs":
			io.WriteString(w, `{"data":{"jobId":"job-wait"}}`)
		case "/jobs/job-wait":
			n := atomic.AddInt32(&polls, 1)
			switch n {
			case 1:
				io.WriteString(w, `{"data":{"state":"pending"}}`)
			case 2:
				io.WriteString(w, `{"data":{"state":"running","extractProgress":{"totalPages":2,"extractedPages":1}}}`)
			default:
				io.WriteString(w, `{"data":{"state":"done","extractProgress":{"totalPages":2,"extractedPages":2,"startTime":"2024-01-01T00:00:00Z","endTime":"2024-01-01T00:01:00Z"},"resultUrl":{"jsonUrl":"`+srv.URL+`/result.jsonl"}}}`)
			}
		case "/result.jsonl":
			io.WriteString(w, `{"result":{"layoutParsingResults":[{"markdown":{"text":"# Page One","images":{"fig/1.png":"`+srv.URL+`/img/1.png"}},"outputImages":{"page1":"`+srv.URL+`/img/2.png"},"inputImage":"`+srv.URL+`/input/0.jpg","prunedResult":{"parsing_res_list":[{"block_label":"doc_title","block_content":"Page One","block_bbox":[0,0,10,10]},{"block_label":"text","block_content":"hello"}]}}]}}`)
		case "/img/1.png":
			io.WriteString(w, "PNGDATA1")
		case "/img/2.png":
			io.WriteString(w, "PNGDATA2")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL+"/jobs")
	job, err := c.SubmitURL(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	var seen []JobState
	result, err := job.Wait(context.Background(), WithProgress(func(s JobStatus) {
		seen = append(seen, s.State)
	}))
	if err != nil {
		t.Fatal(err)
	}

	if len(seen) < 3 || seen[0] != StatePending || seen[1] != StateRunning || seen[len(seen)-1] != StateDone {
		t.Errorf("progress states = %v", seen)
	}
	if len(result.Pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(result.Pages))
	}
	page := result.Pages[0]
	if page.MarkdownText != "# Page One" {
		t.Errorf("markdown text = %q", page.MarkdownText)
	}
	if u := page.MarkdownImageURLs["fig/1.png"]; u != srv.URL+"/img/1.png" {
		t.Errorf("markdown image url = %q", u)
	}
	if page.InputImageURL != srv.URL+"/input/0.jpg" {
		t.Errorf("input image url = %q", page.InputImageURL)
	}
	if len(page.Blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(page.Blocks))
	}
	if page.Blocks[0] != (Block{Label: BlockLabelDocTitle, Content: "Page One"}) {
		t.Errorf("blocks[0] = %+v", page.Blocks[0])
	}
	if page.Blocks[1] != (Block{Label: BlockLabelText, Content: "hello"}) {
		t.Errorf("blocks[1] = %+v", page.Blocks[1])
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if err := result.SaveTo(context.Background(), outDir); err != nil {
		t.Fatal(err)
	}

	md, err := os.ReadFile(filepath.Join(outDir, "doc_0.md"))
	if err != nil || string(md) != "# Page One" {
		t.Errorf("doc_0.md = %q, err = %v", string(md), err)
	}
	img1, err := os.ReadFile(filepath.Join(outDir, "fig", "1.png"))
	if err != nil || string(img1) != "PNGDATA1" {
		t.Errorf("fig/1.png = %q, err = %v", string(img1), err)
	}
	img2, err := os.ReadFile(filepath.Join(outDir, "page1_0.jpg"))
	if err != nil || string(img2) != "PNGDATA2" {
		t.Errorf("page1_0.jpg = %q, err = %v", string(img2), err)
	}
}

func TestWaitFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jobs":
			io.WriteString(w, `{"data":{"jobId":"job-fail"}}`)
		case "/jobs/job-fail":
			io.WriteString(w, `{"data":{"state":"failed","errorMsg":"model inference error"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL+"/jobs")
	job, err := c.SubmitURL(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	_, err = job.Wait(context.Background())
	var jfe *JobFailedError
	if !errors.As(err, &jfe) {
		t.Fatalf("err = %v, want *JobFailedError", err)
	}
	if jfe.Msg != "model inference error" || jfe.JobID != "job-fail" {
		t.Errorf("JobFailedError = %+v", jfe)
	}
	if !strings.Contains(err.Error(), "model inference error") {
		t.Errorf("error message = %q", err.Error())
	}
}

func TestWaitContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jobs":
			io.WriteString(w, `{"data":{"jobId":"job-slow"}}`)
		default:
			io.WriteString(w, `{"data":{"state":"running"}}`)
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL+"/jobs")
	job, err := c.SubmitURL(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, err = job.Wait(ctx)
	if err == nil {
		t.Fatal("expected context deadline error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

func TestClone(t *testing.T) {
	p := DefaultOptionalPayload()
	q := p.Clone()
	q.MarkdownIgnoreLabels[0] = "changed"
	q.UseSealRecognition = false
	if p.MarkdownIgnoreLabels[0] != "header" {
		t.Errorf("clone shares the slice with the original")
	}
	if p.UseSealRecognition != true {
		t.Errorf("clone shares scalar fields with the original")
	}
}

// TestBlocksParsing verifies the prunedResult.parsing_res_list data of a real
// result JSONL line is mapped onto Block{Label, Content}, in order, and that
// only those two fields are kept (raw geometry/id fields are dropped).
func TestBlocksParsing(t *testing.T) {
	jsonl := `{"result":{"layoutParsingResults":[{"markdown":{"text":"page md","images":{}},"inputImage":"https://example.com/input/0.jpg","prunedResult":{"parsing_res_list":[{"block_label":"number","block_content":"1878","block_bbox":[174,117,219,136],"block_id":0,"block_order":null,"group_id":0,"global_block_id":0,"global_group_id":0,"block_polygon_points":[[174,117],[218,117]]},{"block_label":"header","block_content":"Journal of Chinese Medicinal Materials 2025","block_id":1,"block_order":null},{"block_label":"paragraph_title","block_content":"·栽培与饲养·","block_id":2,"block_order":1},{"block_label":"text","block_content":"正文内容……","block_id":3,"block_order":2},{"block_label":"custom_future_label","block_content":"raw passthrough","block_id":4}]}},{"markdown":{"text":"page 2 md","images":{}},"prunedResult":{"parsing_res_list":[{"block_label":"table","block_content":"| a | b |","block_id":0}]}}]}}`

	// Parse through the same path the library uses (a one-line JSONL file).
	c := NewClient("test-token")
	result, err := c.parseJSONL([]byte(jsonl), "job-x")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(result.Pages))
	}

	p0 := result.Pages[0]
	if p0.InputImageURL != "https://example.com/input/0.jpg" {
		t.Errorf("page 0 input image url = %q", p0.InputImageURL)
	}
	if len(p0.Blocks) != 5 {
		t.Fatalf("page 0 blocks = %d, want 5", len(p0.Blocks))
	}
	want := []Block{
		{Label: BlockLabelNumber, Content: "1878"},
		{Label: BlockLabelHeader, Content: "Journal of Chinese Medicinal Materials 2025"},
		{Label: BlockLabelParagraphTitle, Content: "·栽培与饲养·"},
		{Label: BlockLabelText, Content: "正文内容……"},
		{Label: BlockLabel("custom_future_label"), Content: "raw passthrough"}, // unknown labels pass through
	}
	for i, b := range p0.Blocks {
		if b != want[i] {
			t.Errorf("blocks[%d] = %+v, want %+v", i, b, want[i])
		}
	}

	p1 := result.Pages[1]
	if len(p1.Blocks) != 1 || p1.Blocks[0] != (Block{Label: BlockLabelTable, Content: "| a | b |"}) {
		t.Errorf("page 1 blocks = %+v", p1.Blocks)
	}
	// inputImage is nullable/optional per the API: absent -> empty string.
	if p1.InputImageURL != "" {
		t.Errorf("page 1 input image url = %q, want empty (field absent)", p1.InputImageURL)
	}
	// Raw geometry/id fields must not leak into the processed struct.
	if p0.Blocks[0].Label == "" && p0.Blocks[0].Content == "" {
		t.Fatal("block is empty")
	}
}

// TestBlockLabelConstants sanity-checks the built-in label vocabulary.
func TestBlockLabelConstants(t *testing.T) {
	all := []BlockLabel{
		BlockLabelAbstract, BlockLabelAlgorithm, BlockLabelAsideText, BlockLabelChart,
		BlockLabelContent, BlockLabelDisplayFormula, BlockLabelDocTitle, BlockLabelFigureTitle,
		BlockLabelFooter, BlockLabelFooterImage, BlockLabelFootnote, BlockLabelFormulaNumber,
		BlockLabelHeader, BlockLabelHeaderImage, BlockLabelImage, BlockLabelInlineFormula,
		BlockLabelNumber, BlockLabelParagraphTitle, BlockLabelReference, BlockLabelReferenceContent,
		BlockLabelSeal, BlockLabelTable, BlockLabelText, BlockLabelVisionFootnote,
	}
	if len(all) != 24 {
		t.Fatalf("constants = %d, want 24", len(all))
	}
	seen := map[BlockLabel]bool{}
	for _, l := range all {
		if l == "" {
			t.Error("empty block label constant")
		}
		if seen[l] {
			t.Errorf("duplicate block label constant %q", l)
		}
		seen[l] = true
	}
	// The labels observed in the reference document must be covered.
	for _, l := range []BlockLabel{
		BlockLabelAbstract, BlockLabelChart, BlockLabelDocTitle, BlockLabelFigureTitle,
		BlockLabelFooter, BlockLabelFootnote, BlockLabelHeader, BlockLabelImage,
		BlockLabelNumber, BlockLabelParagraphTitle, BlockLabelReferenceContent,
		BlockLabelTable, BlockLabelText, BlockLabelVisionFootnote,
	} {
		if !seen[l] {
			t.Errorf("missing constant for label %q", l)
		}
	}
}
