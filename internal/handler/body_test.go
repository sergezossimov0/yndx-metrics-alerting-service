package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/signature"
)

func TestReadBody_PlainBodyComesFromPooledBuffer(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/update/", strings.NewReader("payload"))

	data, buf, err := readBody(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer putBodyBuffer(buf)
	if string(data) != "payload" {
		t.Fatalf("expected %q, got %q", "payload", data)
	}
	if buf == nil {
		t.Fatal("expected a pooled buffer for a plain body")
	}
}

// A body WithSignature has read is taken as is: no second read, no buffer.
func TestReadBody_VerifiedBodyIsTakenWithoutRereading(t *testing.T) {
	body := []byte("signed payload")
	req := httptest.NewRequest(http.MethodPost, "/update/", nil)
	req.Body = newVerifiedBody(body)

	data, buf, err := readBody(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if buf != nil {
		t.Fatal("expected no buffer for a verified body")
	}
	if &data[0] != &body[0] || len(data) != len(body) {
		t.Fatal("expected the very bytes WithSignature read, not a copy")
	}
}

// A verifiedBody still reads like any body, for a handler that reads r.Body.
func TestVerifiedBody_ReadsLikeAnyBody(t *testing.T) {
	got, err := io.ReadAll(newVerifiedBody([]byte("payload")))
	if err != nil || string(got) != "payload" {
		t.Fatalf("expected %q, got %q (err %v)", "payload", got, err)
	}
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
func (failingBody) Close() error             { return nil }

func TestReadBody_ReadErrorReturnsNoBuffer(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/update/", nil)
	req.Body = failingBody{}

	data, buf, err := readBody(req)
	if err == nil {
		t.Fatal("expected the read error")
	}
	if data != nil || buf != nil {
		t.Fatalf("expected no data and no buffer on error, got %d bytes, buffer %v", len(data), buf != nil)
	}
}

func TestPutBodyBuffer_DropsLargeBuffersAndIgnoresNil(t *testing.T) {
	putBodyBuffer(nil) // must not panic

	large := bytes.NewBuffer(make([]byte, 0, maxPooledBodyBuffer+1))
	large.WriteString("data")
	putBodyBuffer(large)
	// a dropped buffer is left as it was; a pooled one would have been Reset
	if large.Len() == 0 {
		t.Fatal("expected a buffer over the cap to stay out of the pool")
	}

	small := bytes.NewBufferString("data")
	putBodyBuffer(small)
	if small.Len() != 0 {
		t.Fatal("expected a pooled buffer to be reset")
	}
}

// The handlers decode from pooled buffers; batches of different sizes sent
// one after another, signed and unsigned, must each be stored as sent.
func TestUpdatesHandler_PooledBodiesDoNotLeakBetweenRequests(t *testing.T) {
	store := &batchRecorder{}
	h := WithSignature(signKey, zap.NewNop())(
		UpdateMetricsBatchJSONHandler(store, audit.NewPublisher(zap.NewNop()), zap.NewNop()))

	for round := 0; round < 3; round++ {
		for _, n := range []int{40, 1, 5} {
			body, want := gaugeBatch(n, round)
			for _, signed := range []bool{false, true} {
				sig := ""
				if signed {
					sig = signature.Sum(body, signKey)
				}
				req := signedRequest(string(body), sig)
				res := httptest.NewRecorder()
				h.ServeHTTP(res, req)
				if res.Code != http.StatusOK {
					t.Fatalf("round %d, n=%d, signed=%v: expected 200, got %d: %s", round, n, signed, res.Code, res.Body)
				}
				if got := store.last(); got != want {
					t.Fatalf("round %d, n=%d, signed=%v: stored %q, want %q", round, n, signed, got, want)
				}
			}
		}
	}
}

func TestUpdatesHandler_ConcurrentPooledBodiesAreIsolated(t *testing.T) {
	store := &batchRecorder{}
	h := WithSignature(signKey, zap.NewNop())(
		UpdateMetricsBatchJSONHandler(store, audit.NewPublisher(zap.NewNop()), zap.NewNop()))

	const workers, rounds = 8, 50
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				body, _ := gaugeBatch(1+w, w*1000+r)
				req := signedRequest(string(body), signature.Sum(body, signKey))
				res := httptest.NewRecorder()
				h.ServeHTTP(res, req)
				if res.Code != http.StatusOK {
					errs <- fmt.Errorf("worker %d: expected 200, got %d: %s", w, res.Code, res.Body)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// gaugeBatch returns a JSON batch of n gauges tagged with round and the
// canonical form batchRecorder stores for it.
func gaugeBatch(n, round int) ([]byte, string) {
	var body, want strings.Builder
	body.WriteByte('[')
	for i := 0; i < n; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"id":"g%d_%d","type":"gauge","value":%d}`, round, i, i)
		fmt.Fprintf(&want, "g%d_%d=%d;", round, i, i)
	}
	body.WriteByte(']')
	return []byte(body.String()), want.String()
}

// batchRecorder keeps the last stored batch in a canonical form.
type batchRecorder struct {
	mu   sync.Mutex
	prev string
}

func (s *batchRecorder) UpdateMetrics(_ context.Context, metrics []models.Metrics) error {
	var b strings.Builder
	for _, m := range metrics {
		fmt.Fprintf(&b, "%s=%g;", m.ID, *m.Value)
	}
	s.mu.Lock()
	s.prev = b.String()
	s.mu.Unlock()
	return nil
}

func (s *batchRecorder) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prev
}
