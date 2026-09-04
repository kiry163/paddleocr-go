package paddleocr

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strconv"
	"time"
)

// RetryConfig controls the retry behavior applied to idempotent requests:
// job status polls and result downloads. It is used verbatim — build your own
// from DefaultRetryConfig and tweak the fields you care about.
//
// Job submissions are deliberately never retried automatically (a retried
// submit can create duplicate, billable OCR jobs); callers who want to retry
// a submission do so themselves by calling Submit again.
type RetryConfig struct {
	// MaxAttempts is the total number of HTTP attempts, including the first.
	// 1 disables retrying. Default 3.
	MaxAttempts int
	// InitialBackoff is the delay before the first retry. Default 200ms.
	InitialBackoff time.Duration
	// MaxBackoff caps the per-attempt delay (also caps Retry-After). Default
	// 8s.
	MaxBackoff time.Duration
	// Multiplier grows the exponential backoff per attempt. Default 2.
	Multiplier float64
	// JitterFraction adds a random delay of up to JitterFraction * backoff to
	// spread out retries. 0 disables jitter (deterministic). Default 0.1.
	JitterFraction float64
}

// DefaultRetryConfig returns the default retry policy: up to 3 attempts with
// exponential backoff starting at 200ms (x2, capped at 8s) plus small
// jitter.
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxAttempts:    3,
		InitialBackoff: 200 * time.Millisecond,
		MaxBackoff:     8 * time.Second,
		Multiplier:     2,
		JitterFraction: 0.1,
	}
}

// WithRetry replaces the retry policy of the client (DefaultRetryConfig by
// default). Retrying applies to status polls and result downloads only;
// submissions are never retried. The config is used verbatim: to disable
// retrying entirely, pass RetryConfig{MaxAttempts: 1}.
func WithRetry(cfg RetryConfig) Option {
	return func(c *Client) error {
		if cfg.MaxAttempts < 1 {
			return fmt.Errorf("paddleocr: WithRetry MaxAttempts must be >= 1, got %d", cfg.MaxAttempts)
		}
		if cfg.InitialBackoff < 0 || cfg.MaxBackoff < 0 {
			return fmt.Errorf("paddleocr: WithRetry backoffs must not be negative")
		}
		if cfg.JitterFraction < 0 || cfg.JitterFraction > 1 {
			return fmt.Errorf("paddleocr: WithRetry JitterFraction must be within [0,1], got %v", cfg.JitterFraction)
		}
		// Backoff-related fields only matter when there is something to retry.
		if cfg.MaxAttempts > 1 && cfg.Multiplier <= 0 {
			return fmt.Errorf("paddleocr: WithRetry Multiplier must be > 0, got %v", cfg.Multiplier)
		}
		c.retry = cfg
		return nil
	}
}

// retryableHTTP reports whether the given HTTP status counts as a transient
// failure worth retrying (429 and any 5xx).
func retryableHTTP(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// retryDelay computes how long to wait before the next attempt: the
// Retry-After header wins when present, otherwise exponential backoff grows
// with the number of attempts already made. The result is capped at
// MaxBackoff and jitter is added when configured.
func retryDelay(cfg RetryConfig, attemptsMade int, hdr http.Header) time.Duration {
	base := cfg.InitialBackoff
	if attemptsMade > 1 && cfg.Multiplier > 1 {
		grown := time.Duration(float64(base) * math.Pow(cfg.Multiplier, float64(attemptsMade-1)))
		if grown > base {
			base = grown
		}
	}
	if ra, ok := retryAfterFromHeader(hdr); ok {
		base = ra
	}
	if cfg.MaxBackoff > 0 && base > cfg.MaxBackoff {
		base = cfg.MaxBackoff
	}
	if base < 0 {
		base = 0
	}
	if cfg.JitterFraction > 0 {
		base += time.Duration(rand.Float64() * float64(base) * cfg.JitterFraction)
	}
	return base
}

// retryAfterFromHeader parses the Retry-After header (HTTP-date or seconds).
func retryAfterFromHeader(hdr http.Header) (time.Duration, bool) {
	if hdr == nil {
		return 0, false
	}
	raw := hdr.Get("Retry-After")
	if raw == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
	}
	return 0, false
}

// sleepCtx waits for d or aborts when the context is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// contextDone reports whether the context that drove the request is over.
func contextDone(ctx context.Context) bool {
	return ctx.Err() != nil
}
