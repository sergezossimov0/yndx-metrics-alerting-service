package audit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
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

// The default client follows redirects and turns POST into a bodiless GET on
// 301-303, so a 2xx from the redirect target would pass for a delivery. A
// redirect must be a delivery error and the target must never be hit.
func TestHTTPObserver_RedirectIsError(t *testing.T) {
	statuses := []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	}
	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var targetHits atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("/audit", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/elsewhere", status)
			})
			mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, _ *http.Request) {
				targetHits.Add(1)
				w.WriteHeader(http.StatusOK)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			err := NewHTTPObserver(srv.URL+"/audit").Notify(context.Background(), testEvent)

			if err == nil {
				t.Fatalf("expected error for redirect %d", status)
			}
			if !strings.Contains(err.Error(), "/elsewhere") {
				t.Fatalf("expected the error to name the redirect target, got %v", err)
			}
			if n := targetHits.Load(); n != 0 {
				t.Fatalf("expected the redirect not to be followed, target got %d requests", n)
			}
		})
	}
}

// 300 and 304 are 3xx without a Location: not redirects, so they get the
// plain status error instead of "redirect to \"\"".
func TestHTTPObserver_NotModifiedIsStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	}))
	t.Cleanup(srv.Close)

	err := NewHTTPObserver(srv.URL).Notify(context.Background(), testEvent)

	if err == nil || !strings.Contains(err.Error(), "unexpected status 304") {
		t.Fatalf("expected the plain status error for 304, got %v", err)
	}
}
