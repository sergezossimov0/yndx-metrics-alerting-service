package audit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// receivedRequest is what the test receiver saw.
type receivedRequest struct {
	method      string
	contentType string
	event       Event
}

// newReceiver starts a server that records one request and answers with status.
func newReceiver(t *testing.T, status int) (*httptest.Server, <-chan receivedRequest) {
	t.Helper()
	got := make(chan receivedRequest, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		var e Event
		if err := json.Unmarshal(body, &e); err != nil {
			t.Errorf("body %q is not a JSON event: %v", body, err)
		}
		got <- receivedRequest{method: r.Method, contentType: r.Header.Get("Content-Type"), event: e}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func TestHTTPObserver_PostsEventAsJSON(t *testing.T) {
	srv, got := newReceiver(t, http.StatusOK)

	if err := NewHTTPObserver(srv.URL).Notify(context.Background(), testEvent); err != nil {
		t.Fatalf("Notify: %v", err)
	}

	req := <-got
	if req.method != http.MethodPost {
		t.Fatalf("expected POST, got %s", req.method)
	}
	if req.contentType != "application/json" {
		t.Fatalf("expected application/json, got %q", req.contentType)
	}
	if !reflect.DeepEqual(req.event, testEvent) {
		t.Fatalf("expected %+v, got %+v", testEvent, req.event)
	}
}

func TestHTTPObserver_Non2xxIsError(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv, _ := newReceiver(t, status)
			if err := NewHTTPObserver(srv.URL).Notify(context.Background(), testEvent); err == nil {
				t.Fatalf("expected error for status %d", status)
			}
		})
	}
}

func TestHTTPObserver_AcceptsAny2xx(t *testing.T) {
	srv, _ := newReceiver(t, http.StatusAccepted)
	if err := NewHTTPObserver(srv.URL).Notify(context.Background(), testEvent); err != nil {
		t.Fatalf("expected 202 to be accepted, got %v", err)
	}
}

func TestHTTPObserver_UnreachableReceiverIsError(t *testing.T) {
	srv, _ := newReceiver(t, http.StatusOK)
	url := srv.URL
	srv.Close() // nothing listens there any more

	if err := NewHTTPObserver(url).Notify(context.Background(), testEvent); err == nil {
		t.Fatal("expected error for an unreachable receiver")
	}
}

func TestHTTPObserver_CancelledContextIsError(t *testing.T) {
	srv, _ := newReceiver(t, http.StatusOK)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := NewHTTPObserver(srv.URL).Notify(ctx, testEvent); err == nil {
		t.Fatal("expected error for a cancelled context")
	}
}
