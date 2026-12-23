package udl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is the operator's Universal Downloader API (ankitseth.in).
const DefaultBase = "https://ankitseth.in/universal-downloader"

// Client talks to the Universal Downloader HTTP API.
type Client struct {
	Base string
	HTTP *http.Client
}

// New returns a client pointed at base (DefaultBase when empty).
func New(base string) *Client {
	if strings.TrimSpace(base) == "" {
		base = DefaultBase
	}
	return &Client{
		Base: strings.TrimRight(base, "/"),
		HTTP: &http.Client{Timeout: 60 * time.Second},
	}
}

// Platform is one entry of /api/platforms.
type Platform struct {
	Slug   string   `json:"slug"`
	Name   string   `json:"name"`
	Hosts  []string `json:"hosts"`
	Search bool     `json:"search"`
}

// Quality is one downloadable rendition.
type Quality struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Info is the /api/info response for a link.
type Info struct {
	Success   bool      `json:"success"`
	Error     string    `json:"error"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Uploader  string    `json:"uploader"`
	Duration  float64   `json:"duration"`
	Thumbnail string    `json:"thumbnail"`
	Webpage   string    `json:"webpage"`
	Extractor string    `json:"extractor"`
	Single    bool      `json:"single"`
	File      string    `json:"file"`
	Source    string    `json:"source"`
	DirectURL string    `json:"directUrl"`
	Referer   string    `json:"referer"`
	Spotify   bool      `json:"spotify"`
	Qualities []Quality `json:"qualities"`
}

// Job is one entry of /api/jobs.
type Job struct {
	ID       string  `json:"id"`
	URL      string  `json:"url"`
	Quality  string  `json:"quality"`
	Label    string  `json:"label"`
	Status   string  `json:"status"`
	Percent  float64 `json:"percent"`
	Size     string  `json:"size"`
	Speed    string  `json:"speed"`
	ETA      string  `json:"eta"`
	Title    string  `json:"title"`
	FileName string  `json:"fileName"`
	Error    string  `json:"error"`
}

// DownloadRequest is the POST /api/download body.
type DownloadRequest struct {
	URL     string `json:"url"`
	Quality string `json:"quality"`
	Title   string `json:"title"`
	Single  bool   `json:"single"`
	Webpage string `json:"webpage"`
	Referer string `json:"referer"`
}

func (c *Client) doJSON(ctx context.Context, method, path string, body interface{}, out interface{}) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("downloader API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("downloader API bad JSON: %w", err)
	}
	return nil
}

// Platforms lists every supported platform.
func (c *Client) Platforms(ctx context.Context) ([]Platform, error) {
	var out struct {
		Success   bool       `json:"success"`
		Platforms []Platform `json:"platforms"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/platforms", nil, &out); err != nil {
		return nil, err
	}
	return out.Platforms, nil
}

// Info resolves a link into title, qualities and metadata.
func (c *Client) Info(ctx context.Context, link string) (*Info, error) {
	var out Info
	path := "/api/info?url=" + url.QueryEscape(link)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if !out.Success {
		msg := out.Error
		if msg == "" {
			msg = "link could not be read"
		}
		return &out, fmt.Errorf("%s", msg)
	}
	return &out, nil
}

// StartDownload queues a job.
func (c *Client) StartDownload(ctx context.Context, req DownloadRequest) (*Job, error) {
	var out struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
		Job     Job    `json:"job"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/download", req, &out); err != nil {
		return nil, err
	}
	if !out.Success {
		return nil, fmt.Errorf("%s", out.Error)
	}
	return &out.Job, nil
}

// Jobs returns the current job queue.
func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	var out struct {
		Success bool  `json:"success"`
		Jobs    []Job `json:"jobs"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/jobs", nil, &out); err != nil {
		return nil, err
	}
	return out.Jobs, nil
}

// Wait polls until the job reaches a terminal state or ctx expires.
func (c *Client) Wait(ctx context.Context, id string, every time.Duration) (*Job, error) {
	if every <= 0 {
		every = 2 * time.Second
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			jobs, err := c.Jobs(ctx)
			if err != nil {
				continue
			}
			for i := range jobs {
				j := jobs[i]
				if j.ID != id {
					continue
				}
				switch j.Status {
				case "done":
					return &j, nil
				case "error", "failed", "cancelled":
					msg := j.Error
					if msg == "" {
						msg = "job " + j.Status
					}
					return &j, fmt.Errorf("%s", msg)
				}
			}
		}
	}
}

// FetchFile downloads a finished file by its fileName.
func (c *Client) FetchFile(ctx context.Context, fileName string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/file/"+url.PathEscape(fileName), nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("file fetch HTTP %d", resp.StatusCode)
	}
	const maxBytes = 200 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, "", err
	}
	return data, resp.Header.Get("Content-Type"), nil
}
