package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/repository"
)

// BenchmarkCollectOnce measures one runtime poll: runtime.ReadMemStats (it
// stops the world briefly) plus building and storing the batch.
// collectSystemOnce is not benchmarked: gopsutil reads the OS, so its timing
// depends on the machine's state rather than on our code.
func BenchmarkCollectOnce(b *testing.B) {
	a := NewAgent("http://localhost", time.Second, time.Second, repository.NewMemStorage(), zap.NewNop())
	b.ReportAllocs()
	for b.Loop() {
		a.collectOnce(context.Background())
	}
}

// BenchmarkSendBatchJSON measures one report of an agent batch to a local
// server that accepts everything: easyjson, signature, gzip and the HTTP
// round trip over loopback. The round trip dominates the time; the
// allocations show the agent's own share.
func BenchmarkSendBatchJSON(b *testing.B) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	b.Cleanup(ts.Close)

	for _, tc := range []struct {
		name string
		opts []Option
	}{
		{name: "no key"},
		{name: "key", opts: []Option{WithSignKey([]byte("bench-secret-key"))}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			a := NewAgent(ts.URL, time.Second, time.Second, repository.NewMemStorage(), zap.NewNop(), tc.opts...)
			batch := benchdata.AgentBatch()
			b.ReportAllocs()
			for b.Loop() {
				if err := a.sendBatchJSON(context.Background(), batch); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
