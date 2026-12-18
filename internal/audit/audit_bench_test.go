package audit

import (
	"context"
	"path/filepath"
	"testing"

	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
)

// agentEvent is the event of one agent report: the names of its metrics.
func agentEvent() Event {
	batch := benchdata.AgentBatch()
	names := make([]string, len(batch))
	for i, m := range batch {
		names[i] = m.ID
	}
	return Event{TS: 1765800000, Metrics: names, IPAddress: "192.0.2.1"}
}

func newBenchFileObserver(b *testing.B) *FileObserver {
	b.Helper()
	o, err := NewFileObserver(filepath.Join(b.TempDir(), "audit.log"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = o.Close() })
	return o
}

// BenchmarkFileObserverNotify measures one audit line: JSON encoding of the
// event and an append to the file (no fsync).
func BenchmarkFileObserverNotify(b *testing.B) {
	o := newBenchFileObserver(b)
	e := agentEvent()
	b.ReportAllocs()
	for b.Loop() {
		if err := o.Notify(context.Background(), e); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPublisherPublish measures what a handler pays for the audit: with
// no observers (audit disabled) and with the file sink.
func BenchmarkPublisherPublish(b *testing.B) {
	e := agentEvent()

	b.Run("no observers", func(b *testing.B) {
		p := NewPublisher(zap.NewNop())
		b.ReportAllocs()
		for b.Loop() {
			p.Publish(context.Background(), e)
		}
	})

	b.Run("file", func(b *testing.B) {
		p := NewPublisher(zap.NewNop())
		p.Register(newBenchFileObserver(b))
		b.ReportAllocs()
		for b.Loop() {
			p.Publish(context.Background(), e)
		}
	})
}
