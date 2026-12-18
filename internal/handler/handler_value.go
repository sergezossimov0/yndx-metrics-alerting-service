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

// MetricReader reads stored metrics (implemented by *usecase.MetricRead).
// The Get methods report false if there is no metric with that name; the List
// methods return a copy that the caller may keep.
type MetricReader interface {
	GetGauge(ctx context.Context, name string) (float64, bool)
	GetCounter(ctx context.Context, name string) (int64, bool)
	ListGauges(ctx context.Context) map[string]float64
	ListCounters(ctx context.Context) map[string]int64
}

// GetMetricValueJSONHandler handles POST /value/: the body names a metric,
// and the response is the same metric with its current value filled in:
//
//	request:  {"id":"Alloc","type":"gauge"}
//	response: {"id":"Alloc","type":"gauge","value":1.5}
//
// The response codes are 200 with an application/json body, 404 if there is
// no such metric, and 400 for a Content-Type other than application/json, a
// malformed body, a missing name or type, or an unknown type.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Read
//	@Summary Get the value of a metric given as JSON
//	@ID getMetricValueJSON
//	@Accept json
//	@Produce json
//	@Param HashSHA256 header string false "base64 HMAC-SHA256 of the uncompressed body; checked only when the server has a key"
//	@Param metric body models.Metrics true "id and type; value and delta are ignored"
//	@Success 200 {object} models.Metrics "the metric with its current value"
//	@Failure 400 {string} string "invalid body, missing name or type, unknown type, or invalid signature"
//	@Failure 404 {string} string "no such metric"
//	@Router /value/ [post]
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

// ListMetricsHandler handles GET /: an HTML page with all stored metrics, one
// list item per metric ("gauge Alloc = 1.5"). Gauges come first, then
// counters, each sorted by name. Metric names are HTML-escaped, since they
// come from clients.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Read
//	@Summary List all metrics as an HTML page
//	@ID listMetrics
//	@Produce html
//	@Success 200 {string} string "HTML page"
//	@Router / [get]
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
