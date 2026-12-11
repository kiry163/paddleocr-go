# paddleocr-go

Unified Go client for two hosted PaddleOCR-VL parsing services:

| Provider | Value | Service |
|---|---|---|
| `ProviderPaddleOCR` | `"paddleocr"` | Official PaddleOCR-VL async API — `paddleocr.aistudio-app.com` |
| `ProviderBaidu` | `"baidu"` | Baidu Cloud document parsing (PaddleOCR-VL) — `aip.baidubce.com` |

The two services differ in endpoint, authentication, submit format, polling
states and result payload. This library normalizes the *flow* — callers only
pick a provider and pass the matching token; everything else is adapted
internally. Result *content* stays provider-native: you get the whole markdown,
a normalized per-page block list, and the provider's original result JSON to
read any provider-specific detail from.

## Install

```bash
go get github.com/kiry163/paddleocr-go
```

## Retries

Idempotent requests — job status polls and result downloads — are retried
automatically against transient failures, with exponential backoff:

- retried on: transport errors, HTTP `429`, HTTP `>=500`; a `Retry-After`
  header (when present) wins over the computed backoff and is capped at
  `MaxBackoff`
- not retried on: other 4xx, or HTTP 200 with a non-zero service error code
  (business errors like bad parameters or quota)
- a canceled context aborts retrying immediately
- **job submissions are never retried automatically** — a retried submit can
  create duplicate, billable OCR jobs. Call `Submit` again yourself if you
  want to retry.

Defaults (`DefaultRetryConfig()`): 3 attempts, backoff 200ms ×2 capped at 8s,
+10% jitter. Replace the policy with `WithRetry`, which is used verbatim —
start from `DefaultRetryConfig()` and tweak, or pass `RetryConfig{MaxAttempts:
1}` to disable retrying:

```go
client, err := paddleocr.NewClient(paddleocr.ProviderBaidu, token,
	paddleocr.WithRetry(func() paddleocr.RetryConfig {
		cfg := paddleocr.DefaultRetryConfig()
		cfg.MaxAttempts = 5
		cfg.InitialBackoff = 500 * time.Millisecond
		return cfg
	}()),
)
```

## Limits

Local files submitted via `Submit` must be smaller than `MaxFileUploadSize`
(50 MiB); larger files are rejected locally before any upload happens.
Remote http(s) URLs are not pre-checked.

## Quick start

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/kiry163/paddleocr-go"
)

func main() {
	ctx := context.Background()

	// Pick one provider and pass its token.
	//  - paddleocr: an AI Studio access token
	//  - baidu:     the permanent token from the Baidu console
	client, err := paddleocr.NewClient(paddleocr.ProviderPaddleOCR, "your-token")
	if err != nil {
		log.Fatal(err)
	}

	// Submit a local file or a remote http(s) URL; transport is auto-detected.
	job, err := client.Submit(ctx, "./doc.pdf")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("task id: %s\n", job.ID)

	// Poll until done, with an optional progress callback.
	result, err := job.Wait(ctx, paddleocr.WithProgress(func(s paddleocr.JobStatus) {
		fmt.Printf("state: %s\n", s.State)
	}))
	if err != nil {
		log.Fatal(err)
	}

	// 1) Whole-document markdown.
	fmt.Println(result.Markdown)

	// 2) Normalized per-page block view (label + content).
	for _, page := range result.Pages {
		for _, b := range page.Blocks {
			fmt.Printf("page %d [%s] %s\n", page.PageNum, b.Label, b.Content)
		}
	}

	// 3) The provider's original result JSON, for anything not covered by the
	//    normalized view (input images, output images, extra provider fields).
	fmt.Printf("%s", result.JSON)
}
```

Switch provider with `paddleocr.NewClient(paddleocr.ProviderBaidu, "your-token")`
— no other code change needed.

## Result model

```go
type Result struct {
	Provider Provider        // which service produced this
	TaskID   string          // job id / task_id
	Markdown string          // whole-document markdown
	Pages    []Page          // normalized pages, in document order
	JSON     json.RawMessage // provider's original result payload
}

type Page struct {
	PageNum int     // 0-based page index
	Width   int     // provider page-image width in pixels (0 when unknown)
	Height  int     // provider page-image height in pixels (0 when unknown)
	Blocks  []Block // label + content, in reading order
}

type Block struct {
	Label    BlockLabel // semantic type (text, doc_title, table, ...)
	Content  string     // text content (empty for non-text blocks)
	BBox     [4]float64 // [x0,y0,x1,y1] in provider page-image pixels
	LayoutID string     // provider layout id (Baidu); empty for PaddleOCR
	ImageURL string     // cropped figure/chart image URL, when provided
}
```

Geometry and per-figure images are mirrored onto the blocks when the provider
returns them; the raw `Result.JSON` remains the authoritative source for any
provider-specific detail not covered here.

- **`ProviderPaddleOCR`**: block geometry comes from
  `prunedResult.parsing_res_list[].block_bbox`; `ImageURL` comes from
  `markdown.images` (keys look like
  `imgs/img_in_image_box_x0_y0_x1_y1.jpg`) and is matched by label + bbox.
- **`ProviderBaidu`**: `layout_id` comes from each layout; `ImageURL` comes from
  the page's `images[]` (matched by `layout_id`); a table layout's empty text is
  filled from `tables[].markdown` (matched by `layout_id`).

### Block adaptation

`Page.Blocks` normalizes the two services' block views onto `Block`:

- paddleocr: from each page's `prunedResult.parsing_res_list`
  (`block_label` / `block_content` / `block_bbox`).
- Baidu: from each page's `layouts` (`type` → label, `text` → content,
  `layout_id`), with table markdown from `tables[]`.

Unknown labels pass through untouched (`BlockLabel` is a plain string type
with convenience constants for the common vocabulary).

## Options

Common (`Option`, applied to any provider):

```go
paddleocr.WithHTTPClient(hc)              // custom *http.Client
paddleocr.WithPollInterval(5*time.Second)  // poll interval (default 5s)
paddleocr.WithMarkdown(false)              // skip fetching Result.Markdown (default true; Baidu saves one download)
```

The endpoint and model are fixed per provider — `ProviderPaddleOCR` always
uses the official jobs API with `PaddleOCR-VL-1.6`, `ProviderBaidu` always
uses Baidu's document parsing endpoint. What stays tunable (all
provider-scoped; using an option on the wrong provider returns an error):

```go
// ProviderPaddleOCR only
paddleocr.WithDefaultPayload(p) // default optionalPayload for every submission

// ProviderBaidu only
paddleocr.WithBaiduParams(paddleocr.BaiduParams{
	AnalysisChart: paddleocr.Bool(true),
	MergeTables:   paddleocr.Bool(false),
})
paddleocr.WithBaiduFileName("doc.pdf") // default file_name override
```

Per-submission (`SubmitOption`):

```go
// ProviderPaddleOCR only: tweak a copy of the client defaults for one job
job, err := client.Submit(ctx, "./doc.pdf",
	paddleocr.WithPayloadFunc(func(p *paddleocr.OptionalPayload) {
		p.Temperature = 0.5
	}))
// or replace the whole payload:
// paddleocr.WithPayload(paddleocr.OptionalPayload{...})

// ProviderBaidu only: override file_name for one job
job, err := client.Submit(ctx, url,
	paddleocr.WithFileName("page.pdf"))
```

## Status & errors

States are normalized: `pending` / `processing` (running) / `done` / `failed`.

- `*APIError` — the service rejected a submit/query (non-200 for paddleocr;
  non-zero `error_code` for Baidu). Carries code, message, HTTP status.
- `*JobFailedError` — the job itself failed; carries the server reason
  (aistudio `errorMsg` / Baidu `task_error`).

```go
result, err := job.Wait(ctx)
var jfe *paddleocr.JobFailedError
if errors.As(err, &jfe) {
	fmt.Println(jfe.Msg)
}
```

## Command-line demo

```bash
go run ./example -provider paddleocr -token <token> -file ./doc.pdf
go run ./example -provider baidu -token <token> -file https://example.com/doc.pdf
go run ./example -provider baidu -token <token> -file ./doc.pdf -output ./out
# writes out/doc.md (markdown) and out/doc.json (raw result JSON)
```

## Tests

```bash
go test ./...
```

The suite uses `httptest` and covers both providers end to end (submit
formats, polling state normalization, result normalization, JSON passthrough,
failures, cancellation) — no network access required.
