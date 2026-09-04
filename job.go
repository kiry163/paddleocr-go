package paddleocr

import (
	"context"
	"fmt"
	"time"
)

// Job represents a submitted OCR job. Create one via Client.Submit, then
// query or wait on it.
type Job struct {
	// ID is the server-assigned task id (aistudio "jobId" / Baidu
	// "task_id").
	ID     string
	client *Client
}

// JobState is the lifecycle state of a job, normalized across both services.
type JobState string

const (
	// StatePending: queued, not picked up yet.
	StatePending JobState = "pending"
	// StateProcessing: being parsed (aistudio "running" / Baidu
	// "processing").
	StateProcessing JobState = "processing"
	// StateDone: finished successfully (aistudio "done" / Baidu "success").
	StateDone JobState = "done"
	// StateFailed: the job failed.
	StateFailed JobState = "failed"
)

// JobStatus is a snapshot of a job's state returned by Job.Status and passed
// to the progress callback of Job.Wait.
type JobStatus struct {
	State          JobState
	ErrorMsg       string // set when State == StateFailed
	TotalPages     int    // aistudio only; 0 when the service reports none
	ExtractedPages int    // aistudio only
	StartTime      string // RFC3339 timestamp when reported (aistudio only)
	EndTime        string // RFC3339 timestamp when reported (aistudio only)
}

// Status queries the current state of the job exactly once.
func (j *Job) Status(ctx context.Context) (*JobStatus, error) {
	oc, err := j.client.query(ctx, j.ID)
	if err != nil {
		return nil, err
	}
	st := oc.status
	return &st, nil
}

// WaitOption customizes Job.Wait.
type WaitOption func(*waitConfig)

type waitConfig struct {
	onProgress func(JobStatus)
}

// WithProgress registers a callback invoked after every status poll. The
// callback receives a copy of each JobStatus until the job reaches a terminal
// state. When omitted, Wait polls silently.
func WithProgress(f func(JobStatus)) WaitOption {
	return func(cfg *waitConfig) { cfg.onProgress = f }
}

// Wait polls the job until it reaches a terminal state and returns the parsed
// result. It honors ctx cancellation between polls.
//
//   - StateDone   -> downloads the result payload and returns a *Result.
//   - StateFailed -> returns a *JobFailedError carrying the server error.
func (j *Job) Wait(ctx context.Context, opts ...WaitOption) (*Result, error) {
	cfg := waitConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	interval := j.client.pollInterval
	if interval <= 0 {
		interval = DefaultPollInterval
	}

	for {
		oc, err := j.client.query(ctx, j.ID)
		if err != nil {
			return nil, err
		}
		if cfg.onProgress != nil {
			cfg.onProgress(oc.status)
		}

		switch oc.status.State {
		case StateDone:
			return j.client.fetch(ctx, j.ID, oc)
		case StateFailed:
			msg := oc.status.ErrorMsg
			if msg == "" {
				msg = "service did not provide a reason"
			}
			return nil, jobFailedErrorf(j.client.provider, j.ID, msg)
		case StatePending, StateProcessing:
			// keep polling
		default:
			return nil, fmt.Errorf("paddleocr[%s]: job %s in unknown state %q",
				j.client.provider, j.ID, oc.status.State)
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// queryOutcome carries everything a single status poll learned about a job,
// including the download URLs that appear once the job is done.
type queryOutcome struct {
	status      JobStatus
	jsonURL     string // aistudio: resultUrl.jsonUrl; Baidu: parse_result_url
	markdownURL string // aistudio: resultUrl.markdownUrl (informational); Baidu: markdown_url
}

func (c *Client) query(ctx context.Context, taskID string) (*queryOutcome, error) {
	switch c.provider {
	case ProviderPaddleOCR:
		return c.aistudioQuery(ctx, taskID)
	case ProviderBaidu:
		return c.baiduQuery(ctx, taskID)
	default:
		return nil, fmt.Errorf("paddleocr: unsupported provider %q", c.provider)
	}
}

func (c *Client) fetch(ctx context.Context, taskID string, oc *queryOutcome) (*Result, error) {
	switch c.provider {
	case ProviderPaddleOCR:
		return c.aistudioFetch(ctx, taskID, oc)
	case ProviderBaidu:
		return c.baiduFetch(ctx, taskID, oc)
	default:
		return nil, fmt.Errorf("paddleocr: unsupported provider %q", c.provider)
	}
}
