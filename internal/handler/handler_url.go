package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

// Legacy URL-parameter endpoints (iterations 1–6), kept alongside the JSON API:
//   POST /update/{type}/{name}/{value}
//   GET  /value/{type}/{name}

// UpdateMetricsHandler handles POST /update/{type}/{name}/{value}: it updates
// a metric passed in the URL path, for example
//
//	POST /update/gauge/Alloc/1.5
//	POST /update/counter/PollCount/3
//
// A gauge replaces the stored value, a counter adds value to it. On success
// the metric is reported to auditor and the response is 200 with the text
// "OK". The response codes are:
//   - 404 if the name is empty;
//   - 400 for a Content-Type other than text/plain (an empty one is
//     accepted), an unknown type, or a value that does not parse as float64
//     (gauge) or int64 (counter);
//   - 500 if updater fails.
//
// The path parameters are read with chi.URLParam, so the handler must be
// mounted on a chi router with this pattern.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Update
//	@Summary Update a metric given in the URL path
//	@ID updateMetricURL
//	@Accept plain
//	@Produce plain
//	@Param type  path string true "metric type" Enums(gauge, counter)
//	@Param name  path string true "metric name"
//	@Param value path string true "float64 for a gauge, int64 for a counter"
//	@Success 200 {string} string "OK"
//	@Failure 400 {string} string "unknown type, value that does not parse, or wrong Content-Type"
//	@Failure 404 {string} string "empty metric name"
//	@Failure 500 {string} string "storage error"
//	@Router /update/{type}/{name}/{value} [post]
func UpdateMetricsHandler(updater MetricUpdater, auditor AuditPublisher, log *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		contentType := r.Header.Get(headerContentType)
		if contentType != "" && !strings.HasPrefix(contentType, contentTypeTextPlain) {
			http.Error(w, msgInvalidContentType, http.StatusBadRequest)
			return
		}

		metric, err := parseURLMetric(chi.URLParam(r, "type"), chi.URLParam(r, "name"), chi.URLParam(r, "value"))
		if err != nil {
			if errors.Is(err, errMetricNameMissing) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		ctx := r.Context()
		if err := updater.UpdateMetric(ctx, metric); err != nil {
			// server error: logged, the client only gets a generic message
			log.Error(msgFailedUpdateMetric,
				zap.String("metric", metric.ID), zap.String("type", metric.MType), zap.Error(err))
			http.Error(w, msgFailedUpdateMetric, http.StatusInternalServerError)
			return
		}

		publishAudit(r, auditor, *metric)

		w.Header().Set(headerContentType, contentTypeTextPlain)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}
}

// GetMetricValueHandler handles GET /value/{type}/{name}: it returns the
// value of a metric named in the URL path as plain text, for example "1.5"
// for a gauge or "3" for a counter. Gauges are formatted with the fewest
// digits that represent the value exactly.
//
// The response is 404 if there is no such metric or the name is empty, and
// 400 for an unknown type. Like UpdateMetricsHandler, it must be mounted on a
// chi router.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Read
//	@Summary Get the value of a metric given in the URL path
//	@ID getMetricValueURL
//	@Produce plain
//	@Param type path string true "metric type" Enums(gauge, counter)
//	@Param name path string true "metric name"
//	@Success 200 {string} string "the value, e.g. 1.5"
//	@Failure 400 {string} string "unknown type"
//	@Failure 404 {string} string "no such metric"
//	@Router /value/{type}/{name} [get]
func GetMetricValueHandler(reader MetricReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := models.Metrics{ID: chi.URLParam(r, "name"), MType: chi.URLParam(r, "type")}

		ctx := r.Context()
		if err := validateMetricTypeRequest(ctx, &req, reader); err != nil {
			if errors.Is(err, errMetricNotFound) || errors.Is(err, errMetricNameMissing) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var value string
		if req.MType == models.Gauge {
			value = strconv.FormatFloat(*req.Value, 'f', -1, 64)
		} else {
			value = strconv.FormatInt(*req.Delta, 10)
		}

		w.Header().Set(headerContentType, contentTypeTextPlain)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(value))
	}
}

// parseURLMetric converts raw URL path parts into a metric, validated the
// same way as a JSON request. Parse failures keep the strconv error as
// context, so the client sees which value was rejected and why.
func parseURLMetric(metricType, name, rawValue string) (*models.Metrics, error) {
	// a missing name must win over a bad value: it maps to 404, not 400
	if name == "" {
		return nil, errMetricNameMissing
	}

	metric := &models.Metrics{ID: name, MType: metricType}

	switch metricType {
	case models.Gauge:
		v, err := strconv.ParseFloat(rawValue, 64)
		if err != nil {
			return nil, metricError(name, fmt.Errorf("%w: %w", errInvalidGaugeValue, err))
		}
		metric.Value = &v
	case models.Counter:
		d, err := strconv.ParseInt(rawValue, 10, 64)
		if err != nil {
			return nil, metricError(name, fmt.Errorf("%w: %w", errInvalidCounterValue, err))
		}
		metric.Delta = &d
	}

	if err := validateMetricRequest(metric); err != nil {
		return nil, err
	}
	return metric, nil
}
