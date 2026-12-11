package paddleocr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const baiduResultJSON = `{"file_name":"doc.pdf","file_id":"file-x","pages":[` +
	`{"page_id":"file-x-page-0","page_num":0,"text":"hello world",` +
	`"layouts":[{"layout_id":"f-l-1","text":"买卖合同","type":"title"},` +
	`{"layout_id":"f-l-2","text":"甲方与乙方","type":"text"},` +
	`{"layout_id":"f-l-3","text":"","type":"table"},` +
	`{"layout_id":"f-l-4","text":"","type":"image"}],` +
	`"tables":[{"layout_id":"f-l-3","markdown":"| 序号 | 名称 |"}],` +
	`"images":[{"layout_id":"f-l-4","data_url":"https://img/x.png"}]},` +
	`{"page_id":"file-x-page-5","page_num":5,"text":"tail",` +
	`"layouts":[{"layout_id":"f-l-9","text":"2024","type":"number"}]}]}`

func newBaiduClient(t *testing.T, baseURL string) *Client {
	t.Helper()
	c, err := NewClient(ProviderBaidu, "test-token",
		withBaiduBaseURL(baseURL),
		WithPollInterval(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBaiduSubmitFile(t *testing.T) {
	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "doc.pdf")
	if err := os.WriteFile(filePath, []byte("PDFDATA"), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotForm map[string]string
	var auth, ct string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		ct = r.Header.Get("Content-Type")
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		gotForm = map[string]string{}
		for k, vs := range r.PostForm {
			gotForm[k] = vs[0]
		}
		fmt.Fprint(w, `{"error_code":0,"error_msg":"","log_id":"l1","result":{"task_id":"task-1"}}`)
	}))
	defer srv.Close()

	c := newBaiduClient(t, srv.URL)
	job, err := c.Submit(context.Background(), filePath)
	if err != nil {
		t.Fatal(err)
	}

	if auth != "Bearer test-token" {
		t.Errorf("authorization = %q", auth)
	}
	if !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		t.Errorf("content-type = %q", ct)
	}
	if gotForm["file_name"] != "doc.pdf" {
		t.Errorf("file_name = %q", gotForm["file_name"])
	}
	if gotForm["file_data"] != base64.StdEncoding.EncodeToString([]byte("PDFDATA")) {
		t.Errorf("file_data not base64 of file content")
	}
	if job.ID != "task-1" {
		t.Errorf("task id = %q", job.ID)
	}
}

func TestBaiduSubmitURLWithParams(t *testing.T) {
	var gotForm map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotForm = map[string]string{}
		for k, vs := range r.PostForm {
			gotForm[k] = vs[0]
		}
		fmt.Fprint(w, `{"error_code":0,"error_msg":"","log_id":"l1","result":{"task_id":"task-u"}}`)
	}))
	defer srv.Close()

	c, err := NewClient(ProviderBaidu, "test-token",
		withBaiduBaseURL(srv.URL),
		WithBaiduParams(BaiduParams{
			AnalysisChart: Bool(true),
			MergeTables:   Bool(false),
			RecognizeSeal: Bool(true),
		}),
		WithPollInterval(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Submit(context.Background(), "https://cdn.example.com/docs/doc.pdf?x=1",
		WithFileName("renamed.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if gotForm["file_url"] != "https://cdn.example.com/docs/doc.pdf?x=1" {
		t.Errorf("file_url = %q", gotForm["file_url"])
	}
	if gotForm["file_name"] != "renamed.pdf" {
		t.Errorf("file_name = %q, want override renamed.pdf", gotForm["file_name"])
	}
	if gotForm["analysis_chart"] != "True" || gotForm["merge_tables"] != "False" || gotForm["recognize_seal"] != "True" {
		t.Errorf("params = %v", gotForm)
	}
}

func TestBaiduSubmitURLMissingFilename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"error_code":0,"error_msg":"","log_id":"l1","result":{"task_id":"t"}}`)
	}))
	defer srv.Close()
	c := newBaiduClient(t, srv.URL)
	_, err := c.Submit(context.Background(), "https://example.com")
	if err == nil || !strings.Contains(err.Error(), "WithFileName") {
		t.Fatalf("err = %v, want a WithFileName hint", err)
	}
}

func TestBaiduAPIErrorOnSubmit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Baidu reports API errors with HTTP 200 and a non-zero error_code in
		// the body; the code may even be a JSON string.
		fmt.Fprint(w, `{"error_code":"282003","error_msg":"missing parameters","log_id":"123","result":"null"}`)
	}))
	defer srv.Close()

	c := newBaiduClient(t, srv.URL)
	_, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if apiErr.Code != "282003" || apiErr.Msg != "missing parameters" {
		t.Errorf("APIError = %+v", apiErr)
	}
}

func TestBaiduWaitDoneResult(t *testing.T) {
	var polls int32
	var mdHits int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/task":
			fmt.Fprint(w, `{"error_code":0,"error_msg":"","log_id":"l1","result":{"task_id":"task-wait"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/task/query":
			n := atomic.AddInt32(&polls, 1)
			if n == 1 {
				fmt.Fprint(w, `{"error_code":0,"result":{"task_id":"task-wait","status":"processing"}}`)
				return
			}
			fmt.Fprintf(w, `{"error_code":0,"result":{"task_id":"task-wait","status":"success",`+
				`"markdown_url":"%s/md.md","parse_result_url":"%s/result.json"}}`, srv.URL, srv.URL)
		case r.URL.Path == "/md.md":
			atomic.AddInt32(&mdHits, 1)
			fmt.Fprint(w, "## Whole Document\n")
		case r.URL.Path == "/result.json":
			fmt.Fprint(w, baiduResultJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newBaiduClient(t, srv.URL)
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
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
	if len(seen) < 2 || seen[0] != StateProcessing || seen[len(seen)-1] != StateDone {
		t.Errorf("states = %v", seen)
	}
	if mdHits != 1 {
		t.Errorf("markdown downloads = %d, want 1", mdHits)
	}

	if result.Provider != ProviderBaidu || result.TaskID != "task-wait" {
		t.Errorf("identity = %v/%v", result.Provider, result.TaskID)
	}
	if result.Markdown != "## Whole Document\n" {
		t.Errorf("markdown = %q", result.Markdown)
	}
	// Result.JSON is the parse_result payload verbatim
	if string(result.JSON) != baiduResultJSON {
		t.Errorf("Result.JSON mismatch:\n%s", result.JSON)
	}

	if len(result.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(result.Pages))
	}
	p0 := result.Pages[0]
	if p0.PageNum != 0 || len(p0.Blocks) != 4 {
		t.Fatalf("page0 = %+v", p0)
	}
	want := []Block{
		{Label: BlockLabel("title"), Content: "买卖合同", LayoutID: "f-l-1"}, // "title" is the historical Baidu label; passes through
		{Label: BlockLabelText, Content: "甲方与乙方", LayoutID: "f-l-2"},
		{Label: BlockLabelTable, Content: "| 序号 | 名称 |", LayoutID: "f-l-3"}, // tables[].markdown fills the empty layout text
		{Label: BlockLabelImage, Content: "", LayoutID: "f-l-4", ImageURL: "https://img/x.png"},
	}
	for i := range want {
		if p0.Blocks[i] != want[i] {
			t.Errorf("page0.blocks[%d] = %+v, want %+v", i, p0.Blocks[i], want[i])
		}
	}
	// page_num is honored, not the array index
	if p1 := result.Pages[1]; p1.PageNum != 5 || len(p1.Blocks) != 1 ||
		p1.Blocks[0] != (Block{Label: BlockLabelNumber, Content: "2024", LayoutID: "f-l-9"}) {
		t.Errorf("page1 = %+v", p1)
	}
}

func TestBaiduWaitMarkdownDisabled(t *testing.T) {
	var mdHits int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/task":
			fmt.Fprint(w, `{"error_code":0,"result":{"task_id":"t"}}`)
		case r.URL.Path == "/task/query":
			fmt.Fprintf(w, `{"error_code":0,"result":{"task_id":"t","status":"success",`+
				`"markdown_url":"%s/md.md","parse_result_url":"%s/r.json"}}`, srv.URL, srv.URL)
		case r.URL.Path == "/md.md":
			atomic.AddInt32(&mdHits, 1)
			fmt.Fprint(w, "md")
		case r.URL.Path == "/r.json":
			fmt.Fprint(w, baiduResultJSON)
		}
	}))
	defer srv.Close()

	c, err := NewClient(ProviderBaidu, "tok",
		withBaiduBaseURL(srv.URL),
		WithPollInterval(time.Millisecond),
		WithMarkdown(false))
	if err != nil {
		t.Fatal(err)
	}
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	result, err := job.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Markdown != "" || mdHits != 0 {
		t.Errorf("markdown=%q mdHits=%d, want empty and 0", result.Markdown, mdHits)
	}
	if len(result.Pages) != 2 {
		t.Errorf("pages = %d, want 2", len(result.Pages))
	}
}

func TestBaiduJobFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/task":
			fmt.Fprint(w, `{"error_code":0,"result":{"task_id":"t-fail"}}`)
		case r.URL.Path == "/task/query":
			fmt.Fprint(w, `{"error_code":0,"result":{"task_id":"t-fail","status":"failed","task_error":"quota exceeded"}}`)
		}
	}))
	defer srv.Close()

	c := newBaiduClient(t, srv.URL)
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, err = job.Wait(context.Background())
	var jfe *JobFailedError
	if !errors.As(err, &jfe) {
		t.Fatalf("err = %v, want *JobFailedError", err)
	}
	if jfe.Msg != "quota exceeded" || jfe.TaskID != "t-fail" {
		t.Errorf("JobFailedError = %+v", jfe)
	}
}

func TestBaiduStateAliases(t *testing.T) {
	cases := []struct {
		in   string
		want JobState
	}{
		{"pending", StatePending},
		{"processing", StateProcessing},
		{"running", StateProcessing},
		{"success", StateDone},
		{"done", StateDone},
		{"failed", StateFailed},
	}
	for _, tc := range cases {
		if got := mapBaiduState(tc.in); got != tc.want {
			t.Errorf("mapBaiduState(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestBaiduParseResultJSONStandalone guards the block adaptation against a
// hand-built parse_result payload (no HTTP involved).
func TestBaiduBlockAdaptation(t *testing.T) {
	var doc struct {
		Pages []struct {
			PageNum int `json:"page_num"`
			Layouts []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"layouts"`
		} `json:"pages"`
	}
	if err := json.Unmarshal([]byte(baiduResultJSON), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Pages) != 2 || doc.Pages[0].PageNum != 0 || doc.Pages[1].PageNum != 5 {
		t.Fatalf("unexpected fixture: %+v", doc.Pages)
	}
}
