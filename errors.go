package paddleocr

import "fmt"

// APIError is returned when the OCR service itself rejects a request (submit
// or status query), as opposed to the OCR job running into a failed state.
// The two services signal such errors differently (aistudio: non-200 HTTP
// with code/msg in the body; Baidu: HTTP 200 with a non-zero error_code in
// the body), but both surface here uniformly.
type APIError struct {
	// Provider is the service that rejected the request.
	Provider Provider
	// TaskID is the id of the task the request was about, when known
	// (empty for a failed submit).
	TaskID string
	// HTTPStatus is the HTTP status code of the response (0 when the error
	// was reported with HTTP 200 through the body).
	HTTPStatus int
	// Code is the service error code, when the service reports one.
	Code string
	// Msg is the service-provided error description.
	Msg string
	// LogID is the service-side request id (Baidu), when reported.
	LogID string
	// Body is the raw response body, kept for debugging.
	Body []byte
}

func (e *APIError) Error() string {
	where := "request"
	if e.TaskID != "" {
		where = "task " + e.TaskID
	}
	msg := e.Msg
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", e.HTTPStatus)
	}
	if e.Code != "" {
		return fmt.Sprintf("paddleocr[%s]: %s rejected: code %s: %s",
			e.Provider, where, e.Code, msg)
	}
	return fmt.Sprintf("paddleocr[%s]: %s rejected: %s",
		e.Provider, where, msg)
}

// JobFailedError is returned by Job.Wait when the OCR job reaches the failed
// state. Msg carries the server-provided failure reason (aistudio "errorMsg",
// Baidu "task_error").
type JobFailedError struct {
	// Provider is the service that ran the job.
	Provider Provider
	// TaskID is the id of the failed job.
	TaskID string
	// Msg is the failure reason reported by the service.
	Msg string
}

func (e *JobFailedError) Error() string {
	return fmt.Sprintf("paddleocr[%s]: job %s failed: %s",
		e.Provider, e.TaskID, e.Msg)
}

// errWrongProvider reports that an option only applies to a specific provider.
func errWrongProvider(option string, want Provider) error {
	return fmt.Errorf("paddleocr: %s is only valid for provider %s", option, want)
}

// apiErrorFromBody builds an *APIError from a non-success response, extracting
// whatever code/message fields the body carries regardless of spelling.
func apiErrorFromBody(provider Provider, taskID string, status int, body []byte) error {
	code, msg := extractErrorFields(body)
	return &APIError{
		Provider:   provider,
		TaskID:     taskID,
		HTTPStatus: status,
		Code:       code,
		Msg:        msg,
		Body:       append([]byte(nil), body...),
	}
}
