// Package api talks to the Diffed server: device sign-in, account info, upload.
package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client is a small JSON client for /api/collector.
type Client struct {
	Server  string
	Token   string
	Version string
	HTTP    *http.Client
}

// New returns a client with sane timeouts.
func New(server, token, version string) *Client {
	return &Client{Server: strings.TrimRight(server, "/"), Token: token, Version: version, HTTP: &http.Client{Timeout: 60 * time.Second}}
}

// DeviceCode is the start of a device sign-in.
type DeviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	Interval                int    `json:"interval"`
	ExpiresIn               int    `json:"expires_in"`
}

// Me is the signed-in account, as the collector needs it.
type Me struct {
	Login       string   `json:"login"`
	Year        int      `json:"year"`
	Salt        string   `json:"salt"`
	EmailHashes []string `json:"email_hashes"`
	ProfileURL  string   `json:"profile_url"`
	WrapURL     string   `json:"wrap_url"`
}

// UploadResult is the server's answer to one upload part.
type UploadResult struct {
	Received   int    `json:"received"`
	Added      int    `json:"added"`
	Duplicates int    `json:"duplicates"`
	Collector  int    `json:"collector_commits"`
	Total      int    `json:"total_commits"`
	WrapURL    string `json:"wrap_url"`
}

// Error is a JSON error from the server.
type Error struct {
	Status  int
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s (%d)", e.Message, e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s (%d)", e.Code, e.Status)
	}
	return fmt.Sprintf("server answered %d", e.Status)
}

// ErrPending etc. are the device-flow poll states (RFC 8628).
var (
	ErrPending  = errors.New("authorization_pending")
	ErrSlowDown = errors.New("slow_down")
	ErrDenied   = errors.New("access_denied")
	ErrExpired  = errors.New("expired_token")
)

func (c *Client) do(ctx context.Context, method, path string, body []byte, gz bool, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "diffed-collector/"+c.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		e := &Error{Status: res.StatusCode}
		_ = json.Unmarshal(data, e)
		return e
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("unexpected answer from %s: %v", c.Server, err)
		}
	}
	return nil
}

func jsonBody(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// StartDevice asks for a sign-in code.
func (c *Client) StartDevice(ctx context.Context) (*DeviceCode, error) {
	var d DeviceCode
	if err := c.do(ctx, "POST", "/api/collector/device", []byte("{}"), false, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// PollToken asks once whether the code was approved.
func (c *Client) PollToken(ctx context.Context, deviceCode string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	err := c.do(ctx, "POST", "/api/collector/token", jsonBody(map[string]string{"device_code": deviceCode}), false, &out)
	var e *Error
	if errors.As(err, &e) {
		switch e.Code {
		case "authorization_pending":
			return "", ErrPending
		case "slow_down":
			return "", ErrSlowDown
		case "access_denied":
			return "", ErrDenied
		case "expired_token":
			return "", ErrExpired
		}
	}
	if err != nil {
		return "", err
	}
	return out.Token, nil
}

// WaitForToken polls until the code is approved, denied or expired.
func (c *Client) WaitForToken(ctx context.Context, d *DeviceCode, sleep func(time.Duration)) (string, error) {
	interval := time.Duration(d.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	deadline := time.Now().Add(time.Duration(d.ExpiresIn) * time.Second)
	for d.ExpiresIn <= 0 || time.Now().Before(deadline) {
		sleep(interval)
		tok, err := c.PollToken(ctx, d.DeviceCode)
		switch {
		case err == nil:
			return tok, nil
		case errors.Is(err, ErrPending):
		case errors.Is(err, ErrSlowDown):
			interval += 5 * time.Second
		default:
			return "", err
		}
	}
	return "", ErrExpired
}

// Me returns the signed-in account.
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var m Me
	if err := c.do(ctx, "GET", "/api/collector/me", nil, false, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Upload sends one payload part, gzipped.
func (c *Client) Upload(ctx context.Context, payload []byte) (*UploadResult, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(payload); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	var r UploadResult
	if err := c.do(ctx, "POST", "/api/collector/upload", buf.Bytes(), true, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Logout revokes this collector's token on the server.
func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, "DELETE", "/api/collector/token", nil, false, nil)
}
