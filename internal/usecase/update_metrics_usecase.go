package usecase

import (
	"context"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

// MetricUpdateStore is what MetricUpdate needs from a storage. It is declared
// here, next to its consumer, not in the repository package.
type MetricUpdateStore interface {
	Update(ctx context.Context, metric *models.Metrics) error
	// UpdateBatch stores all metrics atomically: either all or none.
	UpdateBatch(ctx context.Context, metrics []models.Metrics) error
}

// NewMetricUpdate returns a MetricUpdate that writes to store.
func NewMetricUpdate(store MetricUpdateStore) MetricUpdate {
	return MetricUpdate{
		store: store,
	}
}

// MetricUpdate stores metrics: a gauge replaces the stored value, a counter
// adds its delta. Use it through a pointer: its methods have pointer
// receivers. It is safe for concurrent use if store is.
type MetricUpdate struct {
	store MetricUpdateStore
}

// UpdateMetric stores one metric. The metric must be valid: the handlers
// check it before the call.
func (mu *MetricUpdate) UpdateMetric(ctx context.Context, metric *models.Metrics) error {
	if err := mu.store.Update(ctx, metric); err != nil {
		return err
	}
	return nil
}

// UpdateMetrics stores a batch of metrics atomically: if it returns an error,
// none of them is stored.
func (mu *MetricUpdate) UpdateMetrics(ctx context.Context, metrics []models.Metrics) error {
	if err := mu.store.UpdateBatch(ctx, metrics); err != nil {
		return err
	}
	return nil
}
