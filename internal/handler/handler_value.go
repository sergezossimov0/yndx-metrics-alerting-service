package handler

import (
	"bytes"
	"context"
	"errors"
	"html"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/mailru/easyjson"
	"go.uber.org/zap"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

const (
	headerContentType = "Content-Type"

	contentTypeTextPlain = "text/plain"
	contentTypeJSON      = "application/json"
	contentTypeHTML      = "text/html"

	msgInvalidContentType = "invalid content type"
	msgInvalidJSONBody    = "invalid JSON body"
	msgFailedUpdateMetric = "failed to update metric"
)

var errMetricNotFound = errors.New("metric not found")

type MetricReader interface {
	GetGauge(ctx context.Context, name string) (float64, bool)
	GetCounter(ctx context.Context, name string) (int64, bool)
	ListGauges(ctx context.Context) map[string]float64
	ListCounters(ctx context.Context) map[string]int64
}

func GetMetricValueJSONHandler(reader MetricReader, log *zap.Logger) http.HandlerFunc {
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

		ctx := r.Context()
		if err := validateMetricTypeRequest(ctx, &req, reader); err != nil {
			if errors.Is(err, errMetricNotFound) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		resBody, err := easyjson.Marshal(req)
		if err != nil {
			log.Error("cannot encode response JSON body", zap.Error(err))
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		w.Header().Set(headerContentType, contentTypeJSON)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(resBody)
	}
}

func validateMetricTypeRequest(ctx context.Context, req *models.Metrics, reader MetricReader) error {
	if req.ID == "" {
		return errMetricNameMissing
	}

	if req.MType == "" {
		return errMetricTypeMissing
	}

	switch req.MType {
	case models.Gauge:
		value, ok := reader.GetGauge(ctx, req.ID)
		if !ok {
			return errMetricNotFound
		}
		req.Value = &value
	case models.Counter:
		value, ok := reader.GetCounter(ctx, req.ID)
		if !ok {
			return errMetricNotFound
		}
		req.Delta = &value
	default:
		return errInvalidMetricType
	}

	return nil
}

// writeListItem writes the start of one list line, up to the value.
//
// Metric names come from clients, so they are HTML-escaped: a name such as
// <script>...</script> would otherwise run in the browser of everyone who
// opens the page. EscapeString returns a name without special characters as
// is, so the usual names cost no allocation.
func writeListItem(buf *bytes.Buffer, kind, name string) {
	buf.WriteString("<li>")
	buf.WriteString(kind)
	buf.WriteByte(' ')
	buf.WriteString(html.EscapeString(name))
	buf.WriteString(" = ")
}

func ListMetricsHandler(reader MetricReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerContentType, contentTypeHTML+"; charset=utf-8")

		ctx := r.Context()
		gauges := reader.ListGauges(ctx)
		counters := reader.ListCounters(ctx)

		gaugeNames := make([]string, 0, len(gauges))
		for name := range gauges {
			gaugeNames = append(gaugeNames, name)
		}
		sort.Strings(gaugeNames)

		counterNames := make([]string, 0, len(counters))
		for name := range counters {
			counterNames = append(counterNames, name)
		}
		sort.Strings(counterNames)

		// The page is built in a pooled buffer and written at once: no string
		// per metric, and the writers below get a single Write.
		buf := getBodyBuffer()
		defer putBodyBuffer(buf)

		buf.WriteString("<html><body><h1>Metrics</h1><ul>")
		for _, name := range gaugeNames {
			writeListItem(buf, "gauge", name)
			buf.Write(strconv.AppendFloat(buf.AvailableBuffer(), gauges[name], 'f', -1, 64))
			buf.WriteString("</li>")
		}
		for _, name := range counterNames {
			writeListItem(buf, "counter", name)
			buf.Write(strconv.AppendInt(buf.AvailableBuffer(), counters[name], 10))
			buf.WriteString("</li>")
		}
		buf.WriteString("</ul></body></html>")
		_, _ = w.Write(buf.Bytes())
	}
}
