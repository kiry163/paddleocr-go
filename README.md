# paddleocr-go

Go client for the [PaddleOCR-VL](https://paddleocr.aistudio-app.com/) async OCR API
(`https://paddleocr.aistudio-app.com/api/v2/ocr/jobs`).

A port of the official Python reference client, packaged as a reusable library:

- **No implicit disk writes** — results are returned in memory; saving is opt-in via
  `JobResult.SaveTo(ctx, dir)` with the destination chosen by the caller.
- **Fully configurable** — API URL, model and API key are passed in; every request
  parameter (`optionalPayload`) can be tweaked per submission, defaulting to the
  reference values.
- **Context-aware** — all calls take `context.Context` for cancellation and deadlines.
- **Typed errors** — a failed job yields `*JobFailedError` carrying the server message
  instead of killing the process.

## Install

```bash
go get github.com/kiry163/paddleocr-go
```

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

	// The API key is required; everything else has sensible defaults.
	client := paddleocr.NewClient("your-api-key",
		paddleocr.WithJobURL(paddleocr.DefaultJobURL), // optional
		paddleocr.WithModel(paddleocr.DefaultModel),   // optional
		paddleocr.WithPollInterval(5*time.Second),     // optional
	)

	// Submit a local file or a remote URL.
	job, err := client.SubmitFile(ctx, "./doc.pdf")
	// job, err := client.SubmitURL(ctx, "https://example.com/doc.pdf")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("job id: %s\n", job.ID)

	// Poll until the job finishes, with an optional progress callback.
	result, err := job.Wait(ctx, paddleocr.WithProgress(func(s paddleocr.JobStatus) {
		fmt.Printf("state: %s, extracted pages: %d/%d\n", s.State, s.ExtractedPages, s.TotalPages)
	}))
	if err != nil {
		log.Fatal(err)
	}

	// Work with the structured result in memory...
	for i, page := range result.Pages {
		fmt.Printf("page %d markdown:\n%s\n", i, page.MarkdownText)

		// Block-level view: prunedResult.parsing_res_list, keeping only
		// the label and the content of each block.
		for _, b := range page.Blocks {
			fmt.Printf("  [%s] %s\n", b.Label, b.Content)
		}
	}

	// ...or save everything (markdown + images) to a directory of your choice.
	if err := result.SaveTo(ctx, "./my-output"); err != nil {
		log.Fatal(err)
	}
}
```

## Tuning request parameters

The request parameters mirror the Python client's `optionalPayload`. Use
`WithPayloadFunc` to tweak a copy of the defaults for a single submission — the
client's defaults are never mutated:

```go
job, err := client.SubmitFile(ctx, "./doc.pdf",
	paddleocr.WithPayloadFunc(func(p *paddleocr.OptionalPayload) {
		p.UseSealRecognition = false // turn seals off for this job only
		p.Temperature = 0.5
	}),
)
```

Or replace the whole set with `WithPayload(paddleocr.OptionalPayload{...})`, or
change the client-wide defaults at construction time:

```go
client := paddleocr.NewClient("key", paddleocr.WithDefaultPayload(myPayload))
```

`DefaultOptionalPayload()` returns the full reference parameter set.

## API overview

| Type | Purpose |
|---|---|
| `NewClient(token, opts...)` | Create a client. Options: `WithJobURL`, `WithModel`, `WithPollInterval`, `WithHTTPClient`, `WithDefaultPayload` |
| `(*Client).SubmitFile(ctx, path, opts...)` | Submit a local file (multipart form) |
| `(*Client).SubmitURL(ctx, url, opts...)` | Submit a remote file URL (JSON body) |
| `(*Client).DownloadImage(ctx, url)` | Download a result image into memory |
| `(*Job).Status(ctx)` | Single status query (`JobStatus`) |
| `(*Job).Wait(ctx, opts...)` | Poll to a terminal state; options: `WithProgress(func(JobStatus))` |
| `(*JobResult).SaveTo(ctx, dir)` | Download markdown + images into `dir` (layout: `doc_N.md`, referenced images, `name_N.jpg`) |
| `Block` / `BlockLabel` | Processed block view keeping only `block_label` + `block_content`; see below |
| `JobFailedError` | Returned when the job ends in the `failed` state |

## Block-level results

Each `PageResult` also carries the block-level view of the page
(`prunedResult.parsing_res_list`), mapped onto `Block` structs that keep only
the two fields callers care about — the raw geometry/id fields
(`block_bbox`, `block_id`, `block_polygon_points`, ...) are dropped:

```go
type Block struct {
	Label   BlockLabel `json:"block_label"`
	Content string     `json:"block_content"`
}
```

`BlockLabel` is a string type with built-in constants for the complete
PP-DocLayoutV3 label vocabulary used by PaddleOCR-VL (24 labels):
`BlockLabelAbstract`, `BlockLabelChart`, `BlockLabelDocTitle`,
`BlockLabelFigureTitle`, `BlockLabelFooter`, `BlockLabelFootnote`,
`BlockLabelHeader`, `BlockLabelImage`, `BlockLabelNumber`,
`BlockLabelParagraphTitle`, `BlockLabelReferenceContent`, `BlockLabelTable`,
`BlockLabelText`, `BlockLabelVisionFootnote`, and the rest of the official set
(`algorithm`, `aside_text`, `content`, `display_formula`, `footer_image`,
`formula_number`, `header_image`, `inline_formula`, `reference`, `seal`).

Labels not in the built-in set still parse fine — they pass through as-is
(unknown `BlockLabel` values are not rejected).

## Command-line demo

The repository ships a CLI demo mirroring the original Python script:

```bash
go run ./example -token <api key> -file ./doc.pdf -output ./out
go run ./example -token <api key> -file https://example.com/doc.pdf
```

## Tests

```bash
go test ./...
```

The test suite uses `httptest` and covers both submission modes, payload
overrides, the full poll/done/save flow, the failed state, and context
cancellation — no network access required.
