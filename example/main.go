// Command paddleocr-demo is a CLI demo of the unified paddleocr library:
// submit a local file or URL to either supported service, wait for
// completion, and print the normalized result plus the raw result JSON.
//
// Usage:
//
//	go run ./example -provider paddleocr|baidu -token <token> -file <local file path or file url> [-output dir]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/kiry163/paddleocr-go"
)

func main() {
	var (
		provider = flag.String("provider", string(paddleocr.ProviderPaddleOCR),
			"ocr service provider: paddleocr or baidu")
		token   = flag.String("token", "", "service token (required)")
		file    = flag.String("file", "", "local file path or file url (required)")
		output  = flag.String("output", "", "optional directory to save doc.md and doc.json")
		pollInt = flag.Duration("poll-interval", paddleocr.DefaultPollInterval, "job polling interval")
	)
	flag.Parse()

	if *token == "" || *file == "" {
		flag.Usage()
		os.Exit(2)
	}

	client, err := paddleocr.NewClient(paddleocr.Provider(*provider), *token,
		paddleocr.WithPollInterval(*pollInt),
	)
	if err != nil {
		log.Fatalf("Failed to create client: %v", err)
	}

	fmt.Printf("Processing file: %s (provider: %s)\n", *file, *provider)
	ctx := context.Background()

	job, err := client.Submit(ctx, *file)
	if err != nil {
		log.Fatalf("Failed to submit job: %v", err)
	}
	fmt.Printf("Job submitted successfully. task id: %s\n", job.ID)
	fmt.Println("Start polling for results")

	result, err := job.Wait(ctx, paddleocr.WithProgress(func(s paddleocr.JobStatus) {
		switch s.State {
		case paddleocr.StatePending:
			fmt.Println("The current status of the job is pending")
		case paddleocr.StateProcessing:
			if s.TotalPages > 0 {
				fmt.Printf("The current status of the job is processing, total pages: %d, extracted pages: %d\n",
					s.TotalPages, s.ExtractedPages)
			} else {
				fmt.Println("The current status of the job is processing...")
			}
		}
	}))
	if err != nil {
		log.Fatalf("Job failed: %v", err)
	}
	fmt.Printf("Job completed, extracted pages: %d\n", len(result.Pages))

	fmt.Printf("\nPages: %d, markdown length: %d, raw json length: %d\n",
		len(result.Pages), len(result.Markdown), len(result.JSON))

	// Normalized per-page block view.
	for _, page := range result.Pages {
		fmt.Printf("--- page %d: %d blocks ---\n", page.PageNum, len(page.Blocks))
		for _, b := range page.Blocks {
			fmt.Printf("  [%s] %s\n", b.Label, b.Content)
		}
	}

	if *output != "" {
		if err := os.MkdirAll(*output, 0o755); err != nil {
			log.Fatalf("Failed to create output dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(*output, "doc.md"), []byte(result.Markdown), 0o644); err != nil {
			log.Fatalf("Failed to save markdown: %v", err)
		}
		if err := os.WriteFile(filepath.Join(*output, "doc.json"), result.JSON, 0o644); err != nil {
			log.Fatalf("Failed to save raw json: %v", err)
		}
		fmt.Printf("\nSaved doc.md and doc.json to %s\n", *output)
	}
}
