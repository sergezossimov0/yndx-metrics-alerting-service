package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// httpTimeout bounds one audit POST. The server wraps HTTPObserver in an
// AsyncObserver, so the timeout does not delay responses to clients; it keeps
// a hung receiver from stalling the queue worker and bounds the time one
// event can take on shutdown.
const httpTimeout = 3 * time.Second

// HTTPObserver sends every event to a remote server as a JSON POST body.
//
// Redirects are not followed: on 301-303 Go's client would repeat the request
// as a GET without the body, and a 2xx from that target would pass for a
// delivery. The event is POSTed only to the configured URL, and a 3xx answer
// is a delivery error.
type HTTPObserver struct {
	url    string
	client *http.Client
}

// NewHTTPObserver returns an observer that POSTs events to url. Each request
// is bounded by a 3 s timeout. Notify blocks until the receiver answers, so
// the server wraps it in an AsyncObserver to keep requests from waiting.
func NewHTTPObserver(url string) *HTTPObserver {
	return &HTTPObserver{
		url: url,
		client: &http.Client{
			Timeout: httpTimeout,
			// return the 3xx response itself instead of following it
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Notify posts the event. A response outside 2xx, a redirect included, is an
// error.
func (o *HTTPObserver) Notify(ctx context.Context, e Event) error {
	body, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("audit http: marshal event: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("audit http: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.client.Do(req)
	if err != nil {
		return fmt.Errorf("audit http: send event: %w", err)
	}
	defer resp.Body.Close()
	// drain so the keep-alive connection can be reused
	_, _ = io.Copy(io.Discard, resp.Body)

	// a 3xx with Location is a redirect (300 and 304 come without one and
	// fall through to the plain status error below)
	if loc := resp.Header.Get("Location"); loc != "" && resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		// name the target so the operator can fix the configured URL
		return fmt.Errorf("audit http: unexpected redirect %d to %q, redirects are not followed",
			resp.StatusCode, loc)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("audit http: unexpected status %d", resp.StatusCode)
	}
	return nil
}
