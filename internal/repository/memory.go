package repository

import (
	"context"
	"maps"
	"sync"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

// MemStorage keeps metrics in memory and is safe for concurrent use.
// The maps are unexported so every access goes through mu. A plain Mutex is
// used instead of RWMutex: metrics are written about as often as they are
// read, and contention is low, where Mutex is simpler and slightly faster.
// Either way the lock costs tens of nanoseconds, negligible next to handling
// an HTTP request (see BenchmarkMemStorage).
type MemStorage struct {
	mu       sync.Mutex
	gauges   map[string]float64
	counters map[string]int64
}

// NewMemStorage returns an empty MemStorage.
func NewMemStorage() *MemStorage {
	return &MemStorage{
		gauges:   make(map[string]float64),
		counters: make(map[string]int64),
	}
}

// Update stores one metric: a gauge replaces the stored value, a counter adds
// its delta. A metric without the value for its type is ignored. The error is
// always nil; it is there to satisfy the storage interfaces.
func (s *MemStorage) Update(_ context.Context, metric *models.Metrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.apply(metric)
	return nil
}

// UpdateBatch applies all metrics under a single lock, so readers never see a
// partially applied batch.
func (s *MemStorage) UpdateBatch(_ context.Context, metrics []models.Metrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range metrics {
		s.apply(&metrics[i])
	}
	return nil
}

// apply stores one metric. The caller must hold mu.
func (s *MemStorage) apply(metric *models.Metrics) {
	if metric.MType == models.Gauge && metric.Value != nil {
		s.gauges[metric.ID] = *metric.Value
	} else if metric.MType == models.Counter && metric.Delta != nil {
		s.counters[metric.ID] += *metric.Delta
	}
}

// SubtractCounters subtracts the deltas of the sent counters. The agent calls
// it after a successful report: subtracting (rather than resetting to zero)
// keeps increments collected between taking the snapshot and this call, so
// none of them is lost or sent twice. Gauges in sent are ignored.
// It is not idempotent: each sent batch must be subtracted exactly once, so
// reports must not overlap (see metricStore in internal/agent).
func (s *MemStorage) SubtractCounters(_ context.Context, sent []models.Metrics) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, m := range sent {
		if m.MType == models.Counter && m.Delta != nil {
			s.counters[m.ID] -= *m.Delta
		}
	}
}

// ListGauges returns a copy of all gauges by name.
func (s *MemStorage) ListGauges(_ context.Context) map[string]float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	// a copy, so callers never see the internal map; Clone sizes it at once
	// instead of growing it while copying
	return maps.Clone(s.gauges)
}

// ListCounters returns a copy of all counters by name.
func (s *MemStorage) ListCounters(_ context.Context) map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	// a copy, so callers never see the internal map
	return maps.Clone(s.counters)
}

// GetGauge returns the value of the gauge name and reports whether it exists.
func (s *MemStorage) GetGauge(_ context.Context, name string) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	v, ok := s.gauges[name]
	return v, ok
}

// GetCounter returns the value of the counter name and reports whether it
// exists.
func (s *MemStorage) GetCounter(_ context.Context, name string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	v, ok := s.counters[name]
	return v, ok
}

// Snapshot returns all currently stored metrics as a flat slice, suitable for
// serializing to disk (see Snapshot).
func (s *MemStorage) Snapshot() []models.Metrics {
	s.mu.Lock()
	defer s.mu.Unlock()

	metrics := make([]models.Metrics, 0, len(s.gauges)+len(s.counters))
	for name, value := range s.gauges {
		v := value
		metrics = append(metrics, models.Metrics{ID: name, MType: models.Gauge, Value: &v})
	}
	for name, delta := range s.counters {
		d := delta
		metrics = append(metrics, models.Metrics{ID: name, MType: models.Counter, Delta: &d})
	}

	return metrics
}

// Restore loads a previously saved snapshot (see Snapshot.Restore),
// overwriting any gauge/counter with the same ID already present.
func (s *MemStorage) Restore(metrics []models.Metrics) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, m := range metrics {
		switch m.MType {
		case models.Gauge:
			if m.Value != nil {
				s.gauges[m.ID] = *m.Value
			}
		case models.Counter:
			if m.Delta != nil {
				s.counters[m.ID] = *m.Delta
			}
		}
	}
}
