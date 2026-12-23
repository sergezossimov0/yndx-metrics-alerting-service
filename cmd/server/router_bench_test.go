package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/signature"
)

var benchSignKey = []byte("bench-secret-key")

// benchRouter builds the server's router over an in-memory store. The store
// saves to a file once an hour, as with a usual STORE_INTERVAL, so requests
// do not write the snapshot. With auditFile set, the audit goes to a file.
func benchRouter(b *testing.B, signKey []byte, auditFile bool) http.Handler {
	b.Helper()
	dir := b.TempDir()
	s := newMemoryStore(memoryConfig(filepath.Join(dir, "metrics.json"), time.Hour, false), zap.NewNop())
	b.Cleanup(s.close)

	pub := audit.NewPublisher(zap.NewNop())
	if auditFile {
		o, err := audit.NewFileObserver(filepath.Join(dir, "audit.log"))
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = o.Close() })
		pub.Register(o)
	}
	return newRouter(s, signKey, pub, zap.NewNop())
}

// serveBench sends the request made by newReq through h on every iteration
// and fails on a status other than 200. Building the request is part of the
// measured time: a real server pays for it too.
func serveBench(b *testing.B, h http.Handler, newReq func() *http.Request) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, newReq())
		if res.Code != http.StatusOK {
			b.Fatalf("expected 200, got %d: %s", res.Code, res.Body)
		}
	}
}

// BenchmarkRouterUpdates measures POST /updates/ with one agent batch through
// the whole middleware chain: logging, gzip, signature, handler, storage,
// audit. Each variant adds one layer to the previous one.
func BenchmarkRouterUpdates(b *testing.B) {
	plain := benchdata.AgentBatchJSON(b)
	compressed := benchdata.AgentBatchGzip(b)
	sig := signature.Sum(plain, benchSignKey)

	cases := []struct {
		name      string
		key       []byte
		gzip      bool
		auditFile bool
	}{
		{name: "plain"},
		{name: "gzip", gzip: true},
		{name: "gzip+key", gzip: true, key: benchSignKey},
		{name: "gzip+key+audit", gzip: true, key: benchSignKey, auditFile: true},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			h := benchRouter(b, tc.key, tc.auditFile)
			body := plain
			if tc.gzip {
				body = compressed
			}
			serveBench(b, h, func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				if tc.gzip {
					// as the agent's http.Client sends it
					req.Header.Set("Content-Encoding", "gzip")
					req.Header.Set("Accept-Encoding", "gzip")
				}
				if tc.key != nil {
					req.Header.Set(signature.Header, sig)
				}
				return req
			})
		})
	}
}

// filledRouter returns a router whose store already holds one agent batch.
func filledRouter(b *testing.B) http.Handler {
	b.Helper()
	h := benchRouter(b, nil, false)
	req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(benchdata.AgentBatchJSON(b)))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		b.Fatalf("fill store: expected 200, got %d: %s", res.Code, res.Body)
	}
	return h
}

// BenchmarkRouterList measures GET /, the HTML page with all metrics, with
// and without a gzip response.
func BenchmarkRouterList(b *testing.B) {
	for _, gz := range []bool{false, true} {
		name := "plain"
		if gz {
			name = "gzip"
		}
		b.Run(name, func(b *testing.B) {
			h := filledRouter(b)
			serveBench(b, h, func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				if gz {
					req.Header.Set("Accept-Encoding", "gzip")
				}
				return req
			})
		})
	}
}

// BenchmarkRouterValue measures POST /value/ for one gauge.
func BenchmarkRouterValue(b *testing.B) {
	h := filledRouter(b)
	body := []byte(`{"id":"HeapAlloc","type":"gauge"}`)
	serveBench(b, h, func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/value/", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return req
	})
}
