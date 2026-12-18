package repository

import (
	"context"
	"testing"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
)

// filledStorage returns a storage holding one agent batch.
func filledStorage(b *testing.B) *MemStorage {
	b.Helper()
	s := NewMemStorage()
	if err := s.UpdateBatch(context.Background(), benchdata.AgentBatch()); err != nil {
		b.Fatal(err)
	}
	return s
}

// BenchmarkMemStorageUpdateBatch measures storing one agent batch, as the
// server does on every POST /updates/ in memory mode. The metrics already
// exist, as in steady state, so the maps do not grow.
func BenchmarkMemStorageUpdateBatch(b *testing.B) {
	s := filledStorage(b)
	batch := benchdata.AgentBatch()
	b.ReportAllocs()
	for b.Loop() {
		if err := s.UpdateBatch(context.Background(), batch); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMemStorageList measures the map copies GET / makes.
func BenchmarkMemStorageList(b *testing.B) {
	s := filledStorage(b)

	b.Run("gauges", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = s.ListGauges(context.Background())
		}
	})
	b.Run("counters", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = s.ListCounters(context.Background())
		}
	})
}

// BenchmarkMemStorageSnapshot measures the flat copy taken by the agent
// before every report and by the server before every save to file.
func BenchmarkMemStorageSnapshot(b *testing.B) {
	s := filledStorage(b)
	b.ReportAllocs()
	for b.Loop() {
		_ = s.Snapshot()
	}
}
