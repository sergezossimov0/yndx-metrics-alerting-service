// Package usecase holds the application logic between the HTTP handlers and
// the storage: MetricUpdate stores metrics, MetricRead reads them.
//
// Each use case declares the storage interface it needs (MetricUpdateStore,
// MetricReadStore) next to itself; repository.MemStorage and
// repository.PostgresStorage satisfy both. The handlers in package handler use
// *MetricUpdate and *MetricRead through their own interfaces.
package usecase

import "context"

// MetricReadStore is what MetricRead needs from a storage. It is declared
// here, next to its consumer, not in the repository package.
type MetricReadStore interface {
	GetGauge(ctx context.Context, name string) (float64, bool)
	GetCounter(ctx context.Context, name string) (int64, bool)
	ListGauges(ctx context.Context) map[string]float64
	ListCounters(ctx context.Context) map[string]int64
}

// NewMetricRead returns a MetricRead that reads from store.
func NewMetricRead(store MetricReadStore) MetricRead {
	return MetricRead{store: store}
}

// MetricRead reads stored metrics. Use it through a pointer: its methods
// have pointer receivers. It is safe for concurrent use if store is.
type MetricRead struct {
	store MetricReadStore
}

// GetGauge returns the value of the gauge name and reports whether it exists.
func (mr *MetricRead) GetGauge(ctx context.Context, name string) (float64, bool) {
	return mr.store.GetGauge(ctx, name)
}

// GetCounter returns the value of the counter name and reports whether it
// exists.
func (mr *MetricRead) GetCounter(ctx context.Context, name string) (int64, bool) {
	return mr.store.GetCounter(ctx, name)
}

// ListGauges returns all gauges by name. The map is a copy owned by the
// caller.
func (mr *MetricRead) ListGauges(ctx context.Context) map[string]float64 {
	return mr.store.ListGauges(ctx)
}

// ListCounters returns all counters by name. The map is a copy owned by the
// caller.
func (mr *MetricRead) ListCounters(ctx context.Context) map[string]int64 {
	return mr.store.ListCounters(ctx)
}
