package paddleocr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// fastRetry returns a deterministic retry config with negligible backoff.
func fastRetry(max int) RetryConfig {
	return RetryConfig{
		MaxAttempts:    max,
		InitialBackoff: time.Millisecond,
		MaxBackoff:     5 * time.Millisecond,
		Multiplier:     2,
		JitterFraction: 0,
	}
}

func TestDownloadRetriesOn5xxThenSucceeds(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := atomic.AddInt32(&hits, 1); n < 3 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, "payload")
	}))
	defer srv.Close()

	c, err := NewClient(ProviderBaidu, "tok", WithRetry(fastRetry(3)))
	if err != nil {
		t.Fatal(err)
	}
	data, err := c.download(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "payload" {
		t.Errorf("payload = %q", data)
	}
	if hits != 3 {
		t.Errorf("attempts = %d, want 3", hits)
	}
}

func TestDownloadRetriesOn429HonorsRetryAfter(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderBaidu, "tok", WithRetry(fastRetry(3)))
	if _, err := c.download(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Errorf("attempts = %d, want 2", hits)
	}
}

func TestDownloadExhaustsRetries(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Error(w, "still down", http.StatusBadGateway)
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderBaidu, "tok", WithRetry(fastRetry(3)))
	_, err := c.download(context.Background(), srv.URL)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if apiErr.HTTPStatus != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", apiErr.HTTPStatus)
	}
	if hits != 3 {
		t.Errorf("attempts = %d, want 3", hits)
	}
}

func TestRetryDisabledWithMaxAttemptsOne(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderBaidu, "tok", WithRetry(RetryConfig{MaxAttempts: 1}))
	if _, err := c.download(context.Background(), srv.URL); err == nil {
		t.Fatal("expected error")
	}
	if hits != 1 {
		t.Errorf("attempts = %d, want 1", hits)
	}
}

func TestSubmitNeverRetried(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	// Default retry config is enabled, but submissions must not retry even
	// when the server is flaky: a retried submit can duplicate a paid job.
	c, err := NewClient(ProviderBaidu, "tok", withBaiduBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Submit(context.Background(), "https://example.com/doc.pdf"); err == nil {
		t.Fatal("expected error")
	}
	if hits != 1 {
		t.Errorf("submit attempts = %d, want 1 (no auto retry)", hits)
	}
}

func TestStatusQueryRetried(t *testing.T) {
	var queryHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/task":
			fmt.Fprint(w, `{"error_code":0,"result":{"task_id":"t-rt"}}`)
		case r.URL.Path == "/task/query":
			if atomic.AddInt32(&queryHits, 1) < 3 {
				http.Error(w, "flaky", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `{"error_code":0,"result":{"task_id":"t-rt","status":"failed","task_error":"done failing"}}`)
		}
	}))
	defer srv.Close()

	c, err := NewClient(ProviderBaidu, "tok",
		withBaiduBaseURL(srv.URL),
		WithRetry(fastRetry(3)))
	if err != nil {
		t.Fatal(err)
	}
	job, err := c.Submit(context.Background(), "https://example.com/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, err = job.Wait(context.Background())
	var jfe *JobFailedError
	if !errors.As(err, &jfe) {
		t.Fatalf("err = %v, want *JobFailedError", err)
	}
	if queryHits != 3 {
		t.Errorf("query attempts = %d, want 3 (2 retries then the real answer)", queryHits)
	}
}

func TestRetryAbortsOnContextCancel(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(50 * time.Millisecond)
		http.Error(w, "late", http.StatusInternalServerError)
	}))
	defer srv.Close()

	c, _ := NewClient(ProviderBaidu, "tok", WithRetry(fastRetry(5)))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	_, err := c.download(ctx, srv.URL)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Errorf("attempts = %d, want 1 (no retry after ctx cancel)", atomic.LoadInt32(&hits))
	}
}

func TestWithRetryValidation(t *testing.T) {
	cases := []RetryConfig{
		{MaxAttempts: 0},
		{MaxAttempts: 2, Multiplier: 0},
		{MaxAttempts: 2, InitialBackoff: -time.Second},
		{MaxAttempts: 2, JitterFraction: 2},
	}
	for _, cfg := range cases {
		if _, err := NewClient(ProviderBaidu, "tok", WithRetry(cfg)); err == nil {
			t.Errorf("expected validation error for %+v", cfg)
		}
	}
	// Default policy is enabled out of the box.
	c, _ := NewClient(ProviderBaidu, "tok")
	if got := c.retry.MaxAttempts; got != 3 {
		t.Errorf("default MaxAttempts = %d, want 3", got)
	}
}
