// Package kinescopeimport copies a customer's Kinescope workspace into a tenant
// (`mediactl import kinescope`): projects, folders, videos, subtitles and posters, keeping the
// original ids. It only reads from Kinescope (GET requests of the public API, contract
// docs/kinescope-compat/contract.md) with the customer's token.
package kinescopeimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// DefaultBaseURL is the public Kinescope API.
const DefaultBaseURL = "https://api.kinescope.io"

// APIError is a non-2xx answer of the API.
type APIError struct {
	Status  int
	Code    int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("kinescope API: HTTP %d (code %d): %s", e.Status, e.Code, e.Message)
}

// Client reads the Kinescope API: Bearer token, at most RPS requests per second, retries on
// 429 (≥ 5 s or Retry-After) and on 5xx/network errors (exponential backoff, 5 attempts), never
// retries other 4xx (contract §4).
type Client struct {
	base    string
	token   string
	http    *http.Client
	minGap  time.Duration
	mu      sync.Mutex
	last    time.Time
	Sleep   func(time.Duration) // tests
	Retries int
}

// NewClient returns a client; rps ≤ 0 means 5 requests per second (below the published 10).
func NewClient(base, token string, rps float64) *Client {
	if rps <= 0 {
		rps = 5
	}
	return &Client{base: base, token: token, http: &http.Client{Timeout: 60 * time.Second},
		minGap: time.Duration(float64(time.Second) / rps), Sleep: time.Sleep, Retries: 5}
}

func (c *Client) wait() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := c.minGap - time.Since(c.last); d > 0 {
		c.Sleep(d)
	}
	c.last = time.Now()
}

// get reads path (with query) into out ({"data": …} envelope handled by the caller's type).
func (c *Client) get(ctx context.Context, path string, out any) error {
	var lastErr error
	for attempt := 1; attempt <= c.Retries; attempt++ {
		c.wait()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")
		res, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			c.Sleep(backoff(attempt))
			continue
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		_ = res.Body.Close()
		if err != nil {
			lastErr = err
			c.Sleep(backoff(attempt))
			continue
		}
		switch {
		case res.StatusCode >= 200 && res.StatusCode < 300:
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("decode %s: %w", path, err)
			}
			return nil
		case res.StatusCode == http.StatusTooManyRequests:
			wait := 5 * time.Second
			if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && time.Duration(s)*time.Second > wait {
				wait = time.Duration(s) * time.Second
			}
			lastErr = apiError(res.StatusCode, body)
			c.Sleep(wait)
		case res.StatusCode >= 500:
			lastErr = apiError(res.StatusCode, body)
			c.Sleep(backoff(attempt))
		default:
			return apiError(res.StatusCode, body)
		}
	}
	return fmt.Errorf("GET %s: giving up after %d attempts: %w", path, c.Retries, lastErr)
}

func backoff(attempt int) time.Duration {
	d := time.Duration(1<<min(attempt-1, 5)) * time.Second
	return min(d, 30*time.Second)
}

func apiError(status int, body []byte) error {
	var e struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return &APIError{Status: status, Code: e.Error.Code, Message: e.Error.Message}
}

// ---- documented objects (only the fields the importer reads) -------------------------------

type Project struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	PrivacyType    string   `json:"privacy_type"`
	PrivacyDomains []string `json:"privacy_domains"`
}

type Folder struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ProjectID string  `json:"project_id"`
	ParentID  *string `json:"parent_id"`
}

type Asset struct {
	Quality      string `json:"quality"`
	Resolution   string `json:"resolution"`
	FileSize     int64  `json:"file_size"`
	DownloadLink string `json:"download_link"`
}

type Subtitle struct {
	ID          string `json:"id"`
	Language    string `json:"language"`
	Description string `json:"description"`
	URL         string `json:"url"`
}

type Poster struct {
	ID       string `json:"id"`
	Active   bool   `json:"active"`
	Status   string `json:"status"`
	Original string `json:"original"`
}

type Video struct {
	ID             string     `json:"id"`
	ProjectID      string     `json:"project_id"`
	FolderID       *string    `json:"folder_id"`
	Title          string     `json:"title"`
	Subtitle       string     `json:"subtitle"`
	Description    string     `json:"description"`
	Status         string     `json:"status"`
	Duration       float64    `json:"duration"`
	Tags           []string   `json:"tags"`
	PrivacyType    string     `json:"privacy_type"`
	PrivacyDomains []string   `json:"privacy_domains"`
	PlayLink       string     `json:"play_link"`
	EmbedLink      string     `json:"embed_link"`
	ShortID        *int64     `json:"short_id"`
	Assets         []Asset    `json:"assets"`
	Poster         *Poster    `json:"poster"`
	Subtitles      []Subtitle `json:"subtitles"`
}

type pageOf[T any] struct {
	Meta struct {
		Pagination struct {
			Page    int `json:"page"`
			PerPage int `json:"per_page"`
			Total   int `json:"total"`
		} `json:"pagination"`
	} `json:"meta"`
	Data []T `json:"data"`
}

// list reads every page of a list endpoint.
func list[T any](ctx context.Context, c *Client, path string, q url.Values) ([]T, error) {
	var out []T
	if q == nil {
		q = url.Values{}
	}
	q.Set("per_page", "100")
	for page := 1; page <= 10000; page++ {
		q.Set("page", strconv.Itoa(page))
		var p pageOf[T]
		if err := c.get(ctx, path+"?"+q.Encode(), &p); err != nil {
			return nil, err
		}
		out = append(out, p.Data...)
		if len(p.Data) == 0 || len(out) >= p.Meta.Pagination.Total {
			return out, nil
		}
	}
	return nil, errors.New("too many pages")
}

// Projects lists the workspace's VOD projects.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	return list[Project](ctx, c, "/v1/projects", url.Values{"catalog_type": {"vod"}})
}

// Folders lists the folders of a project.
func (c *Client) Folders(ctx context.Context, projectID string) ([]Folder, error) {
	return list[Folder](ctx, c, "/v1/projects/"+url.PathEscape(projectID)+"/folders", nil)
}

// VideoIDs lists the videos of a project (ids only are relied on; details come from Video).
func (c *Client) VideoIDs(ctx context.Context, projectID string) ([]Video, error) {
	return list[Video](ctx, c, "/v1/videos", url.Values{"project_id": {projectID}})
}

// Video reads one video with assets, poster and subtitles.
func (c *Client) Video(ctx context.Context, id string) (Video, error) {
	var out struct {
		Data Video `json:"data"`
	}
	err := c.get(ctx, "/v1/videos/"+url.PathEscape(id), &out)
	return out.Data, err
}

// Subtitles lists a video's subtitles (the list shape is partly undocumented: data may be null).
func (c *Client) Subtitles(ctx context.Context, videoID string) ([]Subtitle, error) {
	var out struct {
		Data []Subtitle `json:"data"`
	}
	err := c.get(ctx, "/v1/videos/"+url.PathEscape(videoID)+"/subtitles", &out)
	return out.Data, err
}
