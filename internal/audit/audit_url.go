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
type HTTPObserver struct {
	url    string
	client *http.Client
}

func NewHTTPObserver(url string) *HTTPObserver {
	return &HTTPObserver{
		url:    url,
		client: &http.Client{Timeout: httpTimeout},
	}
}

// Notify posts the event. A response outside 2xx is an error.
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

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("audit http: unexpected status %d", resp.StatusCode)
	}
	return nil
}
