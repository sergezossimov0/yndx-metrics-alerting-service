package signature

import (
	"testing"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
)

var benchKey = []byte("bench-secret-key")

// BenchmarkSum measures signing one agent batch body: the agent signs every
// report, the server every response when a key is set.
func BenchmarkSum(b *testing.B) {
	data := benchdata.AgentBatchJSON(b)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		_ = Sum(data, benchKey)
	}
}

// BenchmarkVerify measures the check the server makes on every signed request.
func BenchmarkVerify(b *testing.B) {
	data := benchdata.AgentBatchJSON(b)
	sig := Sum(data, benchKey)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if !Verify(data, benchKey, sig) {
			b.Fatal("valid signature rejected")
		}
	}
}
