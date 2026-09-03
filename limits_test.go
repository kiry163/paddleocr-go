package paddleocr

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSubmitFileSizeLimit(t *testing.T) {
	// A file above the limit is rejected before any request is sent.
	big := filepath.Join(t.TempDir(), "big.pdf")
	if err := os.WriteFile(big, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, MaxFileUploadSize+1); err != nil {
		t.Fatal(err)
	}

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		fmt.Fprint(w, `{"code":0,"data":{"jobId":"job-x"}}`)
	}))
	defer srv.Close()

	c, err := NewClient(ProviderPaddleOCR, "tok", withAIStudioJobURL(srv.URL+"/jobs"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Submit(context.Background(), big)
	if err == nil {
		t.Fatal("expected size-limit error, got nil")
	}
	if !strings.Contains(err.Error(), "upload limit") {
		t.Errorf("err = %q, want a size-limit message", err)
	}
	if hits != 0 {
		t.Errorf("server hit %d times, want 0 (reject before upload)", hits)
	}

	// A file just under the limit goes through.
	ok := filepath.Join(t.TempDir(), "ok.pdf")
	if err := os.WriteFile(ok, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(ok, MaxFileUploadSize-1); err != nil {
		t.Fatal(err)
	}
	job, err := c.Submit(context.Background(), ok)
	if err != nil {
		t.Fatalf("under-limit file rejected: %v", err)
	}
	if job.ID != "job-x" {
		t.Errorf("job id = %q", job.ID)
	}
}

func TestSubmitRemoteURLNoLocalCheck(t *testing.T) {
	// URL submissions are not stat-able locally and must not hit the local
	// size check; the server decides.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"error_code":0,"error_msg":"","log_id":"l","result":{"task_id":"job-url"}}`)
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderBaidu, "tok", withBaiduBaseURL(srv.URL))
	job, err := c.Submit(context.Background(), "https://cdn.example.com/huge.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if job.ID != "job-url" {
		t.Errorf("job id = %q", job.ID)
	}
}
