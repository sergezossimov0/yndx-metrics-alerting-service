package handler

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/repository"
)

// listPage serves GET / over a storage holding the given metrics.
func listPage(t *testing.T, gauges map[string]float64, counters map[string]int64) string {
	t.Helper()
	store := repository.NewMemStorage()
	for name, v := range gauges {
		if err := store.Update(context.Background(), gaugeMetric(name, v)); err != nil {
			t.Fatal(err)
		}
	}
	for name, d := range counters {
		if err := store.Update(context.Background(), counterMetric(name, d)); err != nil {
			t.Fatal(err)
		}
	}
	res := httptest.NewRecorder()
	ListMetricsHandler(store).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.Code)
	}
	return res.Body.String()
}

// The exact page, taken from the handler before it was rewritten for fewer
// allocations: sorted names, gauges before counters, shortest float form.
func TestListMetricsHandler_ExactPage(t *testing.T) {
	got := listPage(t,
		map[string]float64{
			"HeapAlloc":     2539408,
			"GCCPUFraction": 0.000123456789,
			"Negative":      -1.5,
			"Huge":          math.MaxFloat64,
			"Zero":          0,
		},
		map[string]int64{"PollCount": 9223372036854775807, "Other": -3},
	)

	want := "<html><body><h1>Metrics</h1><ul>" +
		"<li>gauge GCCPUFraction = 0.000123456789</li>" +
		"<li>gauge HeapAlloc = 2539408</li>" +
		"<li>gauge Huge = " + strconv.FormatFloat(math.MaxFloat64, 'f', -1, 64) + "</li>" +
		"<li>gauge Negative = -1.5</li>" +
		"<li>gauge Zero = 0</li>" +
		"<li>counter Other = -3</li>" +
		"<li>counter PollCount = 9223372036854775807</li>" +
		"</ul></body></html>"
	if got != want {
		t.Fatalf("unexpected page:\n got %q\nwant %q", got, want)
	}
}

func TestListMetricsHandler_EmptyStorage(t *testing.T) {
	if got, want := listPage(t, nil, nil), "<html><body><h1>Metrics</h1><ul></ul></body></html>"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func gaugeMetric(name string, v float64) *models.Metrics {
	return &models.Metrics{ID: name, MType: models.Gauge, Value: &v}
}

func counterMetric(name string, d int64) *models.Metrics {
	return &models.Metrics{ID: name, MType: models.Counter, Delta: &d}
}

// Metric names come from clients and must not be able to inject markup.
func TestListMetricsHandler_EscapesMetricNames(t *testing.T) {
	got := listPage(t,
		map[string]float64{`<script>alert(1)</script>`: 1},
		map[string]int64{`a&b"c'd`: 2},
	)

	want := "<html><body><h1>Metrics</h1><ul>" +
		"<li>gauge &lt;script&gt;alert(1)&lt;/script&gt; = 1</li>" +
		"<li>counter a&amp;b&#34;c&#39;d = 2</li>" +
		"</ul></body></html>"
	if got != want {
		t.Fatalf("unexpected page:\n got %q\nwant %q", got, want)
	}
}
