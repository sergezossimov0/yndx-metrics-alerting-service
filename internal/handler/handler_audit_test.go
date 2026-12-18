package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/repository"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/usecase"
)

// auditPublisherMock records the published events.
type auditPublisherMock struct {
	mu      sync.Mutex
	events  []audit.Event
	ctxErrs []error // ctx.Err() at publish time, one per event
}

func (m *auditPublisherMock) Publish(ctx context.Context, e audit.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, e)
	m.ctxErrs = append(m.ctxErrs, ctx.Err())
}

// auditRequest is one request to an update handler and the metric names the
// audit event must carry when the request succeeds.
type auditRequest struct {
	name        string
	target      string
	contentType string
	body        string
	metrics     []string
}

var auditSuccessCases = []auditRequest{
	{"update JSON", "/update/", "application/json", `{"id":"Alloc","type":"gauge","value":1.5}`, []string{"Alloc"}},
	{"update URL", "/update/counter/PollCount/3", "text/plain", "", []string{"PollCount"}},
	{"updates batch", "/updates/", "application/json",
		`[{"id":"Alloc","type":"gauge","value":1.5},{"id":"PollCount","type":"counter","delta":3}]`,
		[]string{"Alloc", "PollCount"}},
	// names are sorted whatever order the batch has
	{"updates batch unsorted", "/updates/", "application/json",
		`[{"id":"PollCount","type":"counter","delta":3},{"id":"HeapAlloc","type":"gauge","value":2},{"id":"Alloc","type":"gauge","value":1.5}]`,
		[]string{"Alloc", "HeapAlloc", "PollCount"}},
}

func newAuditRouter(pub AuditPublisher, updater interface {
	MetricUpdater
	MetricBatchUpdater
}) http.Handler {
	r := chi.NewRouter()
	r.Post("/update/", UpdateMetricsJSONHandler(updater, pub, zap.NewNop()))
	r.Post("/updates/", UpdateMetricsBatchJSONHandler(updater, pub, zap.NewNop()))
	r.Post("/update/{type}/{name}/{value}", UpdateMetricsHandler(updater, pub, zap.NewNop()))
	return r
}

func sendAuditRequest(h http.Handler, tc auditRequest) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body))
	req.RemoteAddr = "192.168.0.42:51234"
	if tc.contentType != "" {
		req.Header.Set("Content-Type", tc.contentType)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	return res
}

func TestUpdateHandlers_PublishAuditEventOnSuccess(t *testing.T) {
	for _, tc := range auditSuccessCases {
		t.Run(tc.name, func(t *testing.T) {
			pub := &auditPublisherMock{}
			uc := usecase.NewMetricUpdate(repository.NewMemStorage())
			before := time.Now().Unix()

			res := sendAuditRequest(newAuditRouter(pub, &uc), tc)

			if res.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
			}
			if len(pub.events) != 1 {
				t.Fatalf("expected 1 audit event, got %d", len(pub.events))
			}
			e := pub.events[0]
			if !reflect.DeepEqual(e.Metrics, tc.metrics) {
				t.Fatalf("expected metrics %v, got %v", tc.metrics, e.Metrics)
			}
			if e.IPAddress != "192.168.0.42" {
				t.Fatalf("expected IP without port, got %q", e.IPAddress)
			}
			if e.TS < before || e.TS > time.Now().Unix() {
				t.Fatalf("timestamp %d is outside the request window", e.TS)
			}
		})
	}
}

// Nothing was stored, so nothing may be audited.
func TestUpdateHandlers_NoAuditEventOnClientError(t *testing.T) {
	cases := []auditRequest{
		{name: "update JSON invalid type", target: "/update/", contentType: "application/json", body: `{"id":"X","type":"nope"}`},
		{name: "update URL invalid value", target: "/update/counter/PollCount/abc", contentType: "text/plain"},
		{name: "updates empty batch", target: "/updates/", contentType: "application/json", body: `[]`},
		{name: "updates one invalid item", target: "/updates/", contentType: "application/json",
			body: `[{"id":"Alloc","type":"gauge","value":1.5},{"id":"X","type":"nope"}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pub := &auditPublisherMock{}
			uc := usecase.NewMetricUpdate(repository.NewMemStorage())

			res := sendAuditRequest(newAuditRouter(pub, &uc), tc)

			if res.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d", res.Code)
			}
			if len(pub.events) != 0 {
				t.Fatalf("expected no audit events, got %+v", pub.events)
			}
		})
	}
}

// failingUpdater fails both single and batch updates.
type failingUpdater struct{}

var errStoreDown = errors.New("store unavailable")

func (failingUpdater) UpdateMetric(context.Context, *models.Metrics) error   { return errStoreDown }
func (failingUpdater) UpdateMetrics(context.Context, []models.Metrics) error { return errStoreDown }

func TestUpdateHandlers_NoAuditEventWhenStoreFails(t *testing.T) {
	for _, tc := range auditSuccessCases {
		t.Run(tc.name, func(t *testing.T) {
			pub := &auditPublisherMock{}

			res := sendAuditRequest(newAuditRouter(pub, failingUpdater{}), tc)

			if res.Code != http.StatusInternalServerError {
				t.Fatalf("expected 500, got %d", res.Code)
			}
			if len(pub.events) != 0 {
				t.Fatalf("expected no audit events, got %+v", pub.events)
			}
		})
	}
}

// The metrics are stored before the audit runs, so a client that goes away
// must not cancel the audit: publishAudit detaches the request context.
func TestUpdateHandlers_AuditContextIgnoresClientCancel(t *testing.T) {
	pub := &auditPublisherMock{}
	uc := usecase.NewMetricUpdate(repository.NewMemStorage())
	tc := auditSuccessCases[0]

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, tc.target, strings.NewReader(tc.body))
	req.Header.Set("Content-Type", tc.contentType)
	newAuditRouter(pub, &uc).ServeHTTP(httptest.NewRecorder(), req)

	if len(pub.ctxErrs) != 1 {
		t.Fatalf("expected 1 audit event, got %d", len(pub.ctxErrs))
	}
	if pub.ctxErrs[0] != nil {
		t.Fatalf("expected a live audit context, got %v", pub.ctxErrs[0])
	}
}
