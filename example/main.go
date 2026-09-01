// Command paddleocr-demo is a CLI demo of the paddleocr library. It mirrors
// the behavior of the original Python reference client: submit a local file or
// URL, poll for completion, and save markdown + images into a user-chosen
// directory.
//
// Usage:
//
//	go run ./example -token <api key> -file <local file path or file url> [-output dir] [-api-url ...] [-model ...]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/kiry163/paddleocr-go"
)

func main() {
	var (
		token   = flag.String("token", "", "api key (required)")
		file    = flag.String("file", "", "local file path or file url (required)")
		output  = flag.String("output", "output", "directory to save markdown and images")
		apiURL  = flag.String("api-url", paddleocr.DefaultJobURL, "ocr jobs api url")
		model   = flag.String("model", paddleocr.DefaultModel, "model name")
		pollInt = flag.Duration("poll-interval", paddleocr.DefaultPollInterval, "job polling interval")
	)
	flag.Parse()

	if *token == "" || *file == "" {
		flag.Usage()
		os.Exit(2)
	}

	client := paddleocr.NewClient(*token,
		paddleocr.WithJobURL(*apiURL),
		paddleocr.WithModel(*model),
		paddleocr.WithPollInterval(*pollInt),
	)

	fmt.Printf("Processing file: %s\n", *file)
	ctx := context.Background()

	var (
		job *paddleocr.Job
		err error
	)
	if strings.HasPrefix(*file, "http") {
		job, err = client.SubmitURL(ctx, *file)
	} else {
		job, err = client.SubmitFile(ctx, *file)
	}
	if err != nil {
		log.Fatalf("Failed to submit job: %v", err)
	}
	fmt.Printf("Job submitted successfully. job id: %s\n", job.ID)
	fmt.Println("Start polling for results")

	result, err := job.Wait(ctx, paddleocr.WithProgress(func(s paddleocr.JobStatus) {
		switch s.State {
		case paddleocr.StatePending:
			fmt.Println("The current status of the job is pending")
		case paddleocr.StateRunning:
			if s.TotalPages > 0 {
				fmt.Printf("The current status of the job is running, total pages: %d, extracted pages: %d\n",
					s.TotalPages, s.ExtractedPages)
			} else {
				fmt.Println("The current status of the job is running...")
			}
		case paddleocr.StateDone:
			fmt.Printf("Job completed, successfully extracted pages: %d, start time: %s, end time: %s\n",
				s.ExtractedPages, s.StartTime, s.EndTime)
		case paddleocr.StateFailed:
			fmt.Printf("Job failed, failure reason: %s\n", s.ErrorMsg)
		}
	}))
	if err != nil {
		log.Fatalf("Job failed: %v", err)
	}

	if err := result.SaveTo(ctx, *output); err != nil {
		log.Fatalf("Failed to save results: %v", err)
	}
	fmt.Printf("Results saved to %s\n", *output)
}
