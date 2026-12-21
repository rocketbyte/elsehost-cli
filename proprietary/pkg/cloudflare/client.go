// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package cloudflare is a small client for the parts of Cloudflare's API that
// sharing on a custom domain needs: zones, tunnels and their configuration,
// and DNS records.
//
// It only talks to Cloudflare's API, over HTTPS, with an API token as a bearer
// token. The token is never put in a URL, an error, or a log, and redirects
// are refused, so it can't be sent anywhere else.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// endpoint is Cloudflare's API.
const endpoint = "https://api.cloudflare.com/client/v4"

// Limits of each request.
const (
	requestTimeout = 30 * time.Second
	maxResponse    = 4 << 20
)

// Permissions an API token needs, named as Cloudflare's dashboard names them.
const (
	PermissionTunnel = "Account · Cloudflare Tunnel · Edit"
	PermissionDNS    = "Zone · DNS · Edit"
	PermissionZone   = "Zone · Zone · Read"
)

// tokenPattern matches API tokens: URL-safe characters, and long enough not to
// be anything else.
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{30,256}$`)

// ErrInvalidToken is returned for text that isn't an API token.
var ErrInvalidToken = errors.New("that isn't a Cloudflare API token: create one in the Cloudflare dashboard " +
	"(My Profile → API Tokens → Create Token) with the permissions " + PermissionTunnel + ", " + PermissionDNS + ", and " + PermissionZone)

// Client calls Cloudflare's API with an API token.
type Client struct {
	token     string
	base      string
	http      *http.Client
	userAgent string
}

// Option changes a Client.
type Option func(*Client)

// WithEndpoint points a client at another API, with its own HTTP client. It's
// for tests.
func WithEndpoint(base string, client *http.Client) Option {
	return func(c *Client) {
		c.base = strings.TrimSuffix(base, "/")
		c.http = client
	}
}

// WithUserAgent sets the User-Agent of requests.
func WithUserAgent(agent string) Option {
	return func(c *Client) { c.userAgent = agent }
}

// New returns a client for an API token, as given (surrounding space is
// ignored). The error never includes the token.
func New(token string, options ...Option) (*Client, error) {
	token = strings.TrimSpace(token)
	if !tokenPattern.MatchString(token) {
		return nil, ErrInvalidToken
	}
	client := &Client{
		token:     token,
		base:      endpoint,
		userAgent: "offload",
		http: &http.Client{
			Timeout: requestTimeout,
			// A redirect would carry the token elsewhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	for _, option := range options {
		option(client)
	}
	return client, nil
}

// String and GoString keep the token out of formatted output.
func (c *Client) String() string   { return "Cloudflare API client" }
func (c *Client) GoString() string { return c.String() }

// envelope is Cloudflare's response format.
type envelope struct {
	Success    bool            `json:"success"`
	Errors     []apiMessage    `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo *struct {
		Page       int `json:"page"`
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

type apiMessage struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Error is an error that Cloudflare returned.
type Error struct {
	// Status is the HTTP status.
	Status int
	// Messages and Codes are Cloudflare's messages and their codes.
	Messages []string
	Codes    []int
	// permission is the permission the request needs, for 403s.
	permission string
}

func (e *Error) Error() string {
	message := strings.Join(e.Messages, "; ")
	if message == "" {
		message = http.StatusText(e.Status)
	}
	// Cloudflare answers some unusable tokens with 403 and an
	// authentication error code.
	for _, code := range e.Codes {
		// 6003/6111: a token that isn't one (a malformed Authorization
		// header); 9109: an invalid token; 1000, 10000: authentication
		// errors.
		if code == 6003 || code == 6111 || code == 9109 || code == 10000 || code == 1000 {
			return "Cloudflare refused the API token (" + message + "): check that it was copied whole, and hasn't expired or been deleted"
		}
	}
	switch e.Status {
	case http.StatusUnauthorized:
		return "Cloudflare refused the API token (" + message + "): it may have expired or been deleted; create a new one"
	case http.StatusForbidden:
		if e.permission != "" {
			return "the Cloudflare API token can't do this (" + message + "): give it the permission " + e.permission
		}
	case http.StatusTooManyRequests:
		return "Cloudflare is rate limiting requests; try again in a minute"
	}
	return "Cloudflare: " + message
}

// IsNotFound tells whether an error is Cloudflare's "not found".
func IsNotFound(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// call sends a request and decodes its result into out (if not nil). The
// permission names what a 403 is missing.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, body, out any, permission string) (*envelope, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		// url.Error includes the URL, which has no secrets; the token is
		// only in a header.
		return nil, fmt.Errorf("unable to reach Cloudflare: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("unable to read Cloudflare's response: %w", err)
	}
	if len(data) > maxResponse {
		return nil, errors.New("cloudflare's response is too large")
	}
	var parsed envelope
	if json.Unmarshal(data, &parsed) != nil {
		if response.StatusCode >= 300 {
			return nil, &Error{Status: response.StatusCode, permission: permission}
		}
		return nil, fmt.Errorf("unexpected response from Cloudflare (status %d)", response.StatusCode)
	}
	if response.StatusCode >= 300 || !parsed.Success {
		apiErr := &Error{Status: response.StatusCode, permission: permission}
		for _, message := range parsed.Errors {
			apiErr.Messages = append(apiErr.Messages, message.Message)
			apiErr.Codes = append(apiErr.Codes, message.Code)
		}
		if apiErr.Status < 300 {
			apiErr.Status = http.StatusBadRequest
		}
		return nil, apiErr
	}
	if out != nil && len(parsed.Result) > 0 && string(parsed.Result) != "null" {
		if err := json.Unmarshal(parsed.Result, out); err != nil {
			return nil, fmt.Errorf("unexpected response from Cloudflare: %w", err)
		}
	}
	return &parsed, nil
}

// segment escapes an id for a URL path.
func segment(id string) string {
	return url.PathEscape(id)
}
