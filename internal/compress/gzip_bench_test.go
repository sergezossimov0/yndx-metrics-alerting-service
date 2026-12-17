package compress

import (
	"bytes"
	"io"
	"testing"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
)

// BenchmarkCompressAgentBatch measures what the agent pays per report: one
// agent batch compressed through the writer pool.
func BenchmarkCompressAgentBatch(b *testing.B) {
	data := benchdata.AgentBatchJSON()
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if _, err := Compress(data); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDecompressAgentBatch measures what the server pays per request:
// NewReader builds a gzip.Reader for every body, then the body is read whole.
func BenchmarkDecompressAgentBatch(b *testing.B) {
	compressed := benchdata.AgentBatchGzip()
	b.ReportAllocs()
	b.SetBytes(int64(len(compressed)))
	for b.Loop() {
		zr, err := NewReader(bytes.NewReader(compressed))
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.ReadAll(zr); err != nil {
			b.Fatal(err)
		}
		if err := zr.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
