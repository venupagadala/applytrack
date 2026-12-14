// Package client is a typed Go client for the applytrack REST API.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/venupagadala/applytrack/internal/applications"
)

// Client calls the applytrack API.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// New returns a Client for baseURL (e.g. https://applytrack-6a8r.onrender.com).
// The timeout is generous because a free-tier host may need ~30s to wake up.
func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 90 * time.Second},
	}
}

// APIError is a non-2xx response from the API.
type APIError struct {
	Status  int
	Message string
	Field   string
}

func (e *APIError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("applytrack API %d: %s: %s", e.Status, e.Field, e.Message)
	}
	return fmt.Sprintf("applytrack API %d: %s", e.Status, e.Message)
}

// Create records a new application. A duplicate job_url returns an *APIError with Status 409.
func (c *Client) Create(ctx context.Context, in applications.NewApplication) (applications.Application, error) {
	var a applications.Application
	err := c.do(ctx, http.MethodPost, "/v1/applications", in, &a)
	return a, err
}

// List returns applications matching f, newest first.
func (c *Client) List(ctx context.Context, f applications.ListFilter) ([]applications.Application, error) {
	q := url.Values{}
	if f.Status != "" {
		q.Set("status", string(f.Status))
	}
	if f.Company != "" {
		q.Set("company", f.Company)
	}
	if f.JobURL != "" {
		q.Set("job_url", f.JobURL)
	}
	if f.Attention {
		q.Set("attention", "true")
	}
	if f.Limit > 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}
	if f.Offset > 0 {
		q.Set("offset", strconv.Itoa(f.Offset))
	}
	path := "/v1/applications"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out struct {
		Items []applications.Application `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out.Items, err
}

// Update applies a partial update.
func (c *Client) Update(ctx context.Context, id int64, p applications.Patch) (applications.Application, error) {
	var a applications.Application
	err := c.do(ctx, http.MethodPatch, "/v1/applications/"+strconv.FormatInt(id, 10), p, &a)
	return a, err
}

// History returns an application's status changes, oldest first.
func (c *Client) History(ctx context.Context, id int64) ([]applications.StatusChange, error) {
	var out struct {
		Items []applications.StatusChange `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/applications/"+strconv.FormatInt(id, 10)+"/history", nil, &out)
	return out.Items, err
}

// Stats returns pipeline totals.
func (c *Client) Stats(ctx context.Context) (applications.Stats, error) {
	var s applications.Stats
	err := c.do(ctx, http.MethodGet, "/v1/stats", nil, &s)
	return s, err
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("applytrack API unreachable: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode >= 300 {
		apiErr := &APIError{Status: res.StatusCode, Message: http.StatusText(res.StatusCode)}
		var e struct {
			Error string `json:"error"`
			Field string `json:"field"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e) == nil && e.Error != "" {
			apiErr.Message, apiErr.Field = e.Error, e.Field
		}
		return apiErr
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
