package paddleocr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Job represents a submitted OCR job. Create one via Client.SubmitFile or
// Client.SubmitURL, then query or wait on it.
type Job struct {
	// ID is the server-assigned job id.
	ID     string
	client *Client
}

// JobState is the lifecycle state of a job as reported by the API.
type JobState string

const (
	StatePending JobState = "pending"
	StateRunning JobState = "running"
	StateDone    JobState = "done"
	StateFailed  JobState = "failed"
)

// JobStatus is a snapshot of a job's state returned by Job.Status and passed
// to the progress callback of Job.Wait.
type JobStatus struct {
	State          JobState
	ErrorMsg       string // set when State == StateFailed
	TotalPages     int
	ExtractedPages int
	StartTime      string // RFC3339 timestamp, set when done
	EndTime        string // RFC3339 timestamp, set when done
	JSONURL        string // result JSONL download URL, set when done
}

type jobQueryResponse struct {
	Data struct {
		State           string `json:"state"`
		ErrorMsg        string `json:"errorMsg"`
		ExtractProgress *struct {
			TotalPages     int    `json:"totalPages"`
			ExtractedPages int    `json:"extractedPages"`
			StartTime      string `json:"startTime"`
			EndTime        string `json:"endTime"`
		} `json:"extractProgress"`
		ResultURL *struct {
			JSONURL string `json:"jsonUrl"`
		} `json:"resultUrl"`
	} `json:"data"`
}

// Status queries the current state of the job exactly once.
func (j *Job) Status(ctx context.Context) (*JobStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.client.jobURL+"/"+j.ID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "bearer "+j.client.token)

	resp, err := j.client.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query job status failed: status %d, body: %s", resp.StatusCode, string(body))
	}

	var raw jobQueryResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse job status response: %w, body: %s", err, string(body))
	}

	st := &JobStatus{State: JobState(raw.Data.State), ErrorMsg: raw.Data.ErrorMsg}
	if p := raw.Data.ExtractProgress; p != nil {
		st.TotalPages = p.TotalPages
		st.ExtractedPages = p.ExtractedPages
		st.StartTime = p.StartTime
		st.EndTime = p.EndTime
	}
	if r := raw.Data.ResultURL; r != nil {
		st.JSONURL = r.JSONURL
	}
	return st, nil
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
//   - StateDone   -> downloads and parses the result JSONL into a JobResult
//   - StateFailed -> returns a *JobFailedError carrying the server error
func (j *Job) Wait(ctx context.Context, opts ...WaitOption) (*JobResult, error) {
	cfg := waitConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	interval := j.client.pollInterval
	if interval <= 0 {
		interval = DefaultPollInterval
	}

	for {
		st, err := j.Status(ctx)
		if err != nil {
			return nil, err
		}
		if cfg.onProgress != nil {
			cfg.onProgress(*st)
		}

		switch st.State {
		case StateDone:
			if st.JSONURL == "" {
				return nil, fmt.Errorf("job %s done but resultUrl.jsonUrl is empty", j.ID)
			}
			return j.client.fetchResult(ctx, st.JSONURL, j.ID)
		case StateFailed:
			return nil, &JobFailedError{JobID: j.ID, Msg: st.ErrorMsg}
		case StatePending, StateRunning, "":
			// keep polling
		default:
			return nil, fmt.Errorf("job %s in unknown state %q", j.ID, st.State)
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
