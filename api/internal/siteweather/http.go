package siteweather

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Bounds on one upstream request.
const (
	// RequestTimeout is how long one attempt may take.
	RequestTimeout = 15 * time.Second
	// maxBody caps what is read from an upstream.
	maxBody = 4 << 20
	// MaxPause is the longest a source is left alone after a 429, whatever
	// Retry-After asks: a skipped tick is a permanent gap.
	MaxPause = 30 * time.Minute
	// DefaultPause is used when a 429 names no time.
	DefaultPause = 10 * time.Minute
)

// fetcher is the HTTP behaviour both upstream clients share: one attempt
// bounded by Timeout, one more after a 5xx or a transport failure, and never
// another after a 429 (the recorder pauses the source instead). Every failure
// comes back as an *UpstreamError holding one of the Reason words.
type fetcher struct {
	HTTP *http.Client
	// Timeout bounds one attempt; zero is RequestTimeout.
	Timeout time.Duration
	// RetryDelay is the wait before the second attempt; zero is one second.
	RetryDelay time.Duration
}

func (f *fetcher) getJSON(ctx context.Context, url string, header http.Header, out any) error {
	err := f.attempt(ctx, url, header, out)
	if err == nil {
		return nil
	}
	if r := ReasonOf(err); r != ReasonUpstream5xx && r != ReasonTimeout && r != ReasonUpstreamError {
		return err // rate limited, bad response: asking again does not help
	}
	if up, ok := err.(*UpstreamError); ok && up.Reason == ReasonUpstreamError && up.status != 0 {
		return err // a 4xx
	}
	delay := f.RetryDelay
	if delay <= 0 {
		delay = time.Second
	}
	select {
	case <-ctx.Done():
		return err
	case <-time.After(delay):
	}
	return f.attempt(ctx, url, header, out)
}

func (f *fetcher) attempt(ctx context.Context, url string, header http.Header, out any) error {
	timeout := f.Timeout
	if timeout <= 0 {
		timeout = RequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return &UpstreamError{Reason: ReasonUpstreamError}
	}
	for k, v := range header {
		req.Header[k] = v
	}
	client := f.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		// The transport's error can carry the address, with a key in it.
		return &UpstreamError{Reason: ReasonOf(err)}
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		return &UpstreamError{Reason: ReasonRateLimited, RetryAfter: retryAfter(res.Header.Get("Retry-After"), time.Now()), status: res.StatusCode}
	case res.StatusCode >= 500:
		return &UpstreamError{Reason: ReasonUpstream5xx, status: res.StatusCode}
	case res.StatusCode != http.StatusOK:
		return &UpstreamError{Reason: ReasonUpstreamError, status: res.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return &UpstreamError{Reason: ReasonOf(err)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &UpstreamError{Reason: ReasonBadResponse}
	}
	return nil
}

// retryAfter reads a Retry-After header: seconds, or an HTTP date. Zero when
// it is absent or unreadable.
func retryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

// PauseFor is how long a source is left alone after a 429 that asked for
// asked: what it asked, DefaultPause when it did not say, never over MaxPause.
func PauseFor(asked time.Duration) time.Duration {
	switch {
	case asked <= 0:
		return DefaultPause
	case asked > MaxPause:
		return MaxPause
	}
	return asked
}
