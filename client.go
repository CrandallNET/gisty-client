package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// httpTransport is a package-level indirection so tests can replace outbound
// HTTP behavior without needing to spin up a real local listener.
var httpTransport http.RoundTripper = http.DefaultTransport

// client contains only the HTTP behavior needed by the CLI. Keeping it small
// makes the API surface easy to reason about and straightforward to test.
type client struct {
	baseURL    *url.URL
	httpClient *http.Client
}

// newClient validates the configured base URL once and installs a redirect
// policy that preserves the original create response because Gisty returns the
// newly created object path in the Location header.
func newClient(rawBaseURL string, timeout time.Duration) (*client, error) {
	parsed, err := url.Parse(rawBaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}

	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("base URL must include scheme and host: %q", rawBaseURL)
	}

	return &client{
		baseURL: parsed,
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: httpTransport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Put submits content using the exact form keys documented by the live service
// and returns the absolute browser URL for the created object.
func (c *client) Put(ctx context.Context, content string, deleteAfterRead bool) (string, error) {
	form := url.Values{}
	form.Set("textInput", content)
	if deleteAfterRead {
		form.Set("deleteAfterRead", "on")
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		joinURLPath(c.baseURL, "create"),
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return "", fmt.Errorf("build create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("submit content: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMovedPermanently && resp.StatusCode != http.StatusSeeOther {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("unexpected create status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	location := resp.Header.Get("Location")
	if location == "" {
		return "", errors.New("create response did not include a Location header")
	}

	resolved, err := c.baseURL.Parse(location)
	if err != nil {
		return "", fmt.Errorf("parse returned location: %w", err)
	}

	return resolved.String(), nil
}

// Get resolves a hash or URL into Gisty's raw endpoint, then returns the exact
// body without adding formatting so callers can redirect or process raw bytes.
func (c *client) Get(ctx context.Context, hashOrURL string) (string, error) {
	identifier, err := normalizeIdentifier(hashOrURL)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		joinURLPath(c.baseURL, identifier, "raw"),
		nil,
	)
	if err != nil {
		return "", fmt.Errorf("build get request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("get content: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read content response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected get status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return string(body), nil
}

// joinURLPath preserves the service origin while rebuilding its path so callers
// can override the base URL with a local or self-hosted deployment cleanly.
func joinURLPath(base *url.URL, parts ...string) string {
	joined := *base
	allParts := make([]string, 0, len(parts)+1)
	allParts = append(allParts, base.Path)
	allParts = append(allParts, parts...)
	joined.Path = path.Join(allParts...)
	return joined.String()
}
