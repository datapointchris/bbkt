// Package bitbucket is a client for the pull request endpoints of Bitbucket
// Data Center's REST API 1.0, and reads which repository a git checkout points at.
package bitbucket

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const apiBase = "/rest/api/1.0"

// Client talks to one Bitbucket Data Center instance with one access token,
// and remembers the username the instance reports for that token.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
	user    string
}

// Options is what NewClient needs: the instance's base URL, the access token,
// and optionally a PEM file of extra certificate authorities to trust.
type Options struct {
	BaseURL string
	Token   string
	CAFile  string
}

// NewClient builds a Client from opts, failing when the CA file cannot be read
// or holds no certificate.
func NewClient(opts Options) (*Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	// Corporate instances commonly terminate TLS with an internally-issued
	// certificate. Adding the CA is the supported fix; there is deliberately no
	// option to skip verification.
	if opts.CAFile != "" {
		pem, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return nil, fmt.Errorf("reading ca_file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("ca_file %s contains no usable certificates", opts.CAFile)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}

	return &Client{
		baseURL: strings.TrimRight(opts.BaseURL, "/"),
		token:   opts.Token,
		http:    &http.Client{Timeout: 30 * time.Second, Transport: transport},
	}, nil
}

// APIError carries the status and Bitbucket's own message, which is far more
// actionable than the status line alone.
type APIError struct {
	Status  int
	Path    string
	Message string
}

// Error names the status and its text, the API path, and Bitbucket's message
// when it sent one.
func (e *APIError) Error() string {
	status := strings.TrimSpace(fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status)))
	if e.Message != "" {
		return fmt.Sprintf("bitbucket %s on %s: %s", status, e.Path, e.Message)
	}
	return fmt.Sprintf("bitbucket %s on %s", status, e.Path)
}

// NotFound reports whether Bitbucket answered that the resource is not there.
//
// Data Center answers 404 for a pull request that does not exist and for one
// the token cannot see, and the two want different remedies. Nothing in the
// response separates them, so callers must not phrase recovery as though the
// first is established — see the hints in cmd/notfound.go.
func (e *APIError) NotFound() bool { return e.Status == http.StatusNotFound }

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	full := c.baseURL + apiBase + path
	if len(query) > 0 {
		full += "?" + query.Encode()
	}

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, full, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// When the caller canceled, the stop was asked for, so it is no fault of the instance.
		if ctx.Err() != nil {
			return err
		}
		return &UnreachableError{URL: c.baseURL, Reason: unreachableReason(err, c.http.Timeout), Err: err}
	}
	defer func() { _ = resp.Body.Close() }()

	// Bitbucket echoes the authenticated username on every response. It is the
	// only way to learn the current user's slug on the 1.0 API — there is no
	// /myself endpoint — and the approve path needs it.
	if u := resp.Header.Get("X-AUSERNAME"); u != "" && u != "anonymous" {
		c.user = u
	}

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode >= 400 {
		return &APIError{Status: resp.StatusCode, Path: path, Message: firstErrorMessage(payload)}
	}
	if out == nil || len(payload) == 0 {
		return nil
	}
	return json.Unmarshal(payload, out)
}

// UnreachableError is a request that never got an answer from the instance:
// the connection, the name lookup, TLS or the wait failed. URL is the
// instance's base URL rather than the endpoint's, since the base URL is what a
// person configured and can fix.
type UnreachableError struct {
	URL    string
	Reason string
	Err    error
}

// Error names the instance and the reason in words.
func (e *UnreachableError) Error() string {
	return fmt.Sprintf("cannot reach %s (%s)", e.URL, e.Reason)
}

// Unwrap returns the HTTP client's own error.
func (e *UnreachableError) Unwrap() error { return e.Err }

// unreachableReason reads the cause at the bottom of a transport failure. Go
// wraps it in the method, the full endpoint URL and the dial address, none of
// which says what went wrong.
func unreachableReason(err error, timeout time.Duration) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsNotFound {
			return "no such host"
		}
		return dnsErr.Err
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Sprintf("no answer within %s", timeout)
	}
	var sysErr *os.SyscallError
	if errors.As(err, &sysErr) {
		return sysErr.Err.Error()
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

// firstErrorMessage reads the first message of Bitbucket's JSON error
// envelope. Any other body, such as a proxy's HTML error page, says nothing
// bbkt can vouch for, so it gives "" and the error names only the status.
func firstErrorMessage(payload []byte) string {
	var envelope struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(payload, &envelope); err == nil && len(envelope.Errors) > 0 {
		return envelope.Errors[0].Message
	}
	return ""
}

// page is one page of a listing whose rows are T. The rows decode with the
// envelope around them, so a page's bytes are parsed once.
type page[T any] struct {
	Size          int  `json:"size"`
	Limit         int  `json:"limit"`
	IsLastPage    bool `json:"isLastPage"`
	NextPageStart int  `json:"nextPageStart"`
	Values        []T  `json:"values"`
}

// listingPageSize is how many rows a walk asks for in each request. Pages are
// read one after another, so a small one costs a round trip for every few rows.
// An instance may cap a page lower, and the walk follows the pages it returns.
const listingPageSize = 1000

// paged walks Bitbucket's start/limit pagination and reports whether rows were
// left behind.
//
// A nil limit walks to the last page. That is how a caller says "every row",
// and it is a separate answer from any number, because no number expresses it
// and a caller that needs it, such as reading every comment thread, has no
// count it could pick. A limit of zero collects nothing and issues no request,
// since asking the server for rows the caller does not want spends a round trip
// on an answer that gets discarded.
//
// The bool is the server's own stop reason carried up. Whoever renders rows
// cannot tell a full page from the end of the data, and re-deriving it from the
// row count is wrong in exactly the case where the count equals the limit.
//
// collect takes a page's rows and reports how many it kept, which is fewer than
// the page held on the page the limit lands in the middle of.
func paged[T any](
	ctx context.Context,
	c *Client,
	path string,
	query url.Values,
	limit *int,
	collect func(rows []T) (kept int),
) (bool, error) {
	if limit != nil && *limit <= 0 {
		return false, nil
	}
	if query == nil {
		query = url.Values{}
	}
	pageSize := listingPageSize
	if limit != nil && *limit < pageSize {
		pageSize = *limit
	}

	got := 0
	start := 0
	for {
		query.Set("start", strconv.Itoa(start))
		query.Set("limit", strconv.Itoa(pageSize))

		var p page[T]
		if err := c.do(ctx, http.MethodGet, path, query, nil, &p); err != nil {
			return false, err
		}
		held, kept := len(p.Values), collect(p.Values)
		got += kept

		if limit != nil && got >= *limit {
			// The limit stopped the walk. Rows are left behind when this page
			// held more than was kept, or when the server has further pages.
			return kept < held || !p.IsLastPage, nil
		}
		if p.IsLastPage || held == 0 {
			return false, nil
		}
		start = p.NextPageStart
	}
}

// Whoami returns the authenticated username, issuing a cheap request if no
// response has populated it yet.
func (c *Client) Whoami(ctx context.Context) (string, error) {
	if c.user != "" {
		return c.user, nil
	}
	q := url.Values{"limit": []string{"1"}}
	if err := c.do(ctx, http.MethodGet, "/inbox/pull-requests", q, nil, nil); err != nil {
		return "", err
	}
	if c.user == "" {
		return "", fmt.Errorf("bitbucket did not identify the authenticated user; check the token")
	}
	return c.user, nil
}
