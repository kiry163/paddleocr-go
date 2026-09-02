package paddleocr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// JobFailedError is returned by Job.Wait when the OCR job ends in the failed
// state. Msg carries the server-provided failure reason.
type JobFailedError struct {
	JobID string
	Msg   string
}

func (e *JobFailedError) Error() string {
	return fmt.Sprintf("ocr job %s failed: %s", e.JobID, e.Msg)
}

// JobResult is the parsed outcome of a finished job. It holds the markdown
// text and image URLs of every page in memory; nothing is written to disk
// unless the caller explicitly calls SaveTo.
type JobResult struct {
	// JobID is the id of the job that produced this result.
	JobID string
	// Pages holds one entry per layoutParsingResults element, in document
	// order.
	Pages []PageResult
	// RawJSONL is the untouched result payload for advanced use.
	RawJSONL []byte

	client *Client
}

// PageResult is a single parsed page of the result.
type PageResult struct {
	// MarkdownText is the markdown body of the page.
	MarkdownText string
	// MarkdownImageURLs maps the image path referenced by the markdown
	// (relative to the output directory) to its download URL.
	MarkdownImageURLs map[string]string
	// OutputImageURLs maps the output image name to its download URL.
	OutputImageURLs map[string]string
	// InputImageURL is the page's input image: the JPEG image that was fed to
	// the OCR model for this page. The server returns it as a pre-signed URL
	// (URL-return mode); when URL-return mode is disabled it carries
	// Base64-encoded image data instead. Empty when the field is absent/null.
	InputImageURL string
	// Blocks is the block-level view of the page (prunedResult.parsing_res_list),
	// in document order. Each Block keeps only the label and the content.
	Blocks []Block
}

// jsonlLine is the shape of one line of the result JSONL file.
type jsonlLine struct {
	Result struct {
		LayoutParsingResults []struct {
			Markdown struct {
				Text   string            `json:"text"`
				Images map[string]string `json:"images"`
			} `json:"markdown"`
			OutputImages map[string]string `json:"outputImages"`
			// InputImage is the page input image (URL or Base64 string),
			// sibling of Markdown and PrunedResult.
			InputImage string `json:"inputImage"`
			// PrunedResult carries the block-level parsing data; it sits at
			// the same level as Markdown within each layoutParsingResults
			// element.
			PrunedResult struct {
				ParsingResList []Block `json:"parsing_res_list"`
			} `json:"prunedResult"`
		} `json:"layoutParsingResults"`
	} `json:"result"`
}

func (c *Client) fetchResult(ctx context.Context, jsonlURL, jobID string) (*JobResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jsonlURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download result jsonl: status %d", resp.StatusCode)
	}
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return c.parseJSONL(content, jobID)
}

// parseJSONL parses the raw result JSONL content into a JobResult.
func (c *Client) parseJSONL(content []byte, jobID string) (*JobResult, error) {
	result := &JobResult{JobID: jobID, RawJSONL: content, client: c}
	for _, rawLine := range strings.Split(string(content), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		var entry jsonlLine
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, fmt.Errorf("failed to parse result jsonl line: %w", err)
		}
		for _, lpr := range entry.Result.LayoutParsingResults {
			result.Pages = append(result.Pages, PageResult{
				MarkdownText:      lpr.Markdown.Text,
				MarkdownImageURLs: lpr.Markdown.Images,
				OutputImageURLs:   lpr.OutputImages,
				InputImageURL:     lpr.InputImage,
				Blocks:            lpr.PrunedResult.ParsingResList,
			})
		}
	}
	return result, nil
}

// SaveTo downloads the markdown documents and every referenced image into dir,
// replicating the layout of the reference Python client:
//
//	dir/doc_0.md            markdown of the first page
//	dir/<image path>        images referenced by the markdown
//	dir/<name>_0.jpg        output images
//
// It is purely opt-in: results stay in memory unless this is called.
func (r *JobResult) SaveTo(ctx context.Context, dir string) error {
	client := r.client
	if client == nil {
		client = NewClient("") // fallback, only reachable for hand-built results
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	pageNum := 0
	for _, page := range r.Pages {
		mdFilename := filepath.Join(dir, fmt.Sprintf("doc_%d.md", pageNum))
		if err := os.WriteFile(mdFilename, []byte(page.MarkdownText), 0o644); err != nil {
			return err
		}

		for imgPath, imgURL := range page.MarkdownImageURLs {
			fullPath := filepath.Join(dir, imgPath)
			if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
				return err
			}
			data, err := client.DownloadImage(ctx, imgURL)
			if err != nil {
				return err
			}
			if err := os.WriteFile(fullPath, data, 0o644); err != nil {
				return err
			}
		}

		for imgName, imgURL := range page.OutputImageURLs {
			data, err := client.DownloadImage(ctx, imgURL)
			if err != nil {
				return err
			}
			filename := filepath.Join(dir, fmt.Sprintf("%s_%d.jpg", imgName, pageNum))
			if err := os.WriteFile(filename, data, 0o644); err != nil {
				return err
			}
		}
		pageNum++
	}
	return nil
}
