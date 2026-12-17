package usecase

import (
	"context"
	"testing"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/repository"
)

// BenchmarkUpdateMetrics measures the use case of POST /updates/ over the
// in-memory storage: validation of the batch plus the store.
func BenchmarkUpdateMetrics(b *testing.B) {
	uc := NewMetricUpdate(repository.NewMemStorage())
	batch := benchdata.AgentBatch()
	b.ReportAllocs()
	for b.Loop() {
		if err := uc.UpdateMetrics(context.Background(), batch); err != nil {
			b.Fatal(err)
		}
	}
}
