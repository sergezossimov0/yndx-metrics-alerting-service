package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.uber.org/zap"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

var (
	errMetricNameMissing   = errors.New("metric name is missing")
	errMetricTypeMissing   = errors.New("metric type is missing")
	errInvalidMetricType   = errors.New("invalid metric type")
	errInvalidGaugeValue   = errors.New("invalid gauge value")
	errInvalidCounterValue = errors.New("invalid counter value")
	errEmptyBatch          = errors.New("empty metrics batch")
)

const msgFailedUpdateMetrics = "failed to update metrics"

// MetricUpdater stores a single metric (implemented by *usecase.MetricUpdate).
// The metric is already validated: a gauge carries Value, a counter Delta.
type MetricUpdater interface {
	UpdateMetric(ctx context.Context, metric *models.Metrics) error
}

// UpdateMetricsJSONHandler handles POST /update/ with one metric as a JSON
// object in the body:
//
//	{"id":"Alloc","type":"gauge","value":1.5}
//	{"id":"PollCount","type":"counter","delta":3}
//
// A gauge replaces the stored value, a counter adds delta to it. On success
// the metric is reported to auditor and the response is 200 with the text
// "OK". The response codes are:
//   - 400 for a Content-Type other than application/json (an empty one is
//     accepted), a malformed body, a missing name or type, an unknown type, or
//     a missing value or delta;
//   - 500 if updater fails; the error is logged, the client gets a generic
//     message.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Update
//	@Summary Update one metric given as JSON
//	@ID updateMetricJSON
//	@Accept json
//	@Produce plain
//	@Param HashSHA256 header string false "base64 HMAC-SHA256 of the uncompressed body; checked only when the server has a key"
//	@Param metric body models.Metrics true "metric: value for a gauge, delta for a counter"
//	@Success 200 {string} string "OK"
//	@Failure 400 {string} string "invalid body, metric or signature"
//	@Failure 500 {string} string "storage error"
//	@Router /update/ [post]
func UpdateMetricsJSONHandler(updater MetricUpdater, auditor AuditPublisher, log *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		contentType := r.Header.Get(headerContentType)
		if contentType != "" && !strings.HasPrefix(contentType, contentTypeJSON) {
			http.Error(w, msgInvalidContentType, http.StatusBadRequest)
			return
		}

		var req models.Metrics
		if err := decodeBody(r, &req); err != nil {
			// client error: not logged, the access log already records the 400
			http.Error(w, msgInvalidJSONBody, http.StatusBadRequest)
			return
		}

		if err := validateMetricRequest(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		ctx := r.Context()
		if err := updater.UpdateMetric(ctx, &req); err != nil {
			// server error: logged, the client only gets a generic message
			log.Error(msgFailedUpdateMetric,
				zap.String("metric", req.ID), zap.String("type", req.MType), zap.Error(err))
			http.Error(w, msgFailedUpdateMetric, http.StatusInternalServerError)
			return
		}

		publishAudit(r, auditor, req)

		w.Header().Set(headerContentType, contentTypeTextPlain)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}
}

// MetricBatchUpdater stores a batch of metrics atomically: either all of them
// or none (implemented by *usecase.MetricUpdate).
type MetricBatchUpdater interface {
	UpdateMetrics(ctx context.Context, metrics []models.Metrics) error
}

// UpdateMetricsBatchJSONHandler handles POST /updates/ with a JSON array of
// metrics, each in the same form as for UpdateMetricsJSONHandler. This is the
// endpoint the agent reports to.
//
// The batch is all-or-nothing: if any metric is invalid, the request is
// rejected with 400 and nothing is stored; the message names the position of
// the bad item ("batch item #2: ..."). An empty batch is a client error too,
// since there is nothing to update. On success all metrics are reported to
// auditor in one event and the response is 200 with the text "OK"; if updater
// fails, the response is 500.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Update
//	@Summary Update a batch of metrics, all or nothing
//	@Description The agent sends its batches here, gzip-compressed (Content-Encoding: gzip).
//	@ID updateMetricsBatch
//	@Accept json
//	@Produce plain
//	@Param HashSHA256 header string false "base64 HMAC-SHA256 of the uncompressed body; checked only when the server has a key"
//	@Param metrics body []models.Metrics true "non-empty array of metrics"
//	@Success 200 {string} string "OK"
//	@Failure 400 {string} string "invalid body, empty batch, invalid item (batch item #N: ...) or signature"
//	@Failure 500 {string} string "storage error"
//	@Router /updates/ [post]
func UpdateMetricsBatchJSONHandler(updater MetricBatchUpdater, auditor AuditPublisher, log *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		contentType := r.Header.Get(headerContentType)
		if contentType != "" && !strings.HasPrefix(contentType, contentTypeJSON) {
			http.Error(w, msgInvalidContentType, http.StatusBadRequest)
			return
		}

		var req models.MetricsList
		if err := decodeBody(r, &req); err != nil {
			http.Error(w, msgInvalidJSONBody, http.StatusBadRequest)
			return
		}

		if len(req) == 0 {
			http.Error(w, errEmptyBatch.Error(), http.StatusBadRequest)
			return
		}

		for i := range req {
			if err := validateMetricRequest(&req[i]); err != nil {
				http.Error(w, fmt.Sprintf("batch item #%d: %v", i, err), http.StatusBadRequest)
				return
			}
		}

		if err := updater.UpdateMetrics(r.Context(), req); err != nil {
			log.Error(msgFailedUpdateMetrics, zap.Int("count", len(req)), zap.Error(err))
			http.Error(w, msgFailedUpdateMetrics, http.StatusInternalServerError)
			return
		}

		publishAudit(r, auditor, req...)

		w.Header().Set(headerContentType, contentTypeTextPlain)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}
}

// validateMetricRequest checks a metric for /update/ and /updates/. Errors name
// the metric (`metric "Alloc": invalid gauge value`), so both endpoints share
// one format; a batch only prefixes the item position. A missing name is
// returned as is, since there is nothing to name.
func validateMetricRequest(req *models.Metrics) error {
	if req.ID == "" {
		return errMetricNameMissing
	}

	if req.MType == "" {
		return metricError(req.ID, errMetricTypeMissing)
	}

	switch req.MType {
	case models.Gauge:
		if req.Value == nil {
			return metricError(req.ID, errInvalidGaugeValue)
		}
	case models.Counter:
		if req.Delta == nil {
			return metricError(req.ID, errInvalidCounterValue)
		}
	default:
		return metricError(req.ID, errInvalidMetricType)
	}

	return nil
}

// metricError attaches the metric name to a validation error, keeping it
// matchable with errors.Is.
func metricError(name string, err error) error {
	return fmt.Errorf("metric %q: %w", name, err)
}
