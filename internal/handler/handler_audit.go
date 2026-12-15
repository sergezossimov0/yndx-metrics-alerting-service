package handler

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

// AuditPublisher receives an audit event after metrics were stored
// successfully (implemented by *audit.Publisher).
type AuditPublisher interface {
	Publish(ctx context.Context, e audit.Event)
}

// publishAudit reports the stored metrics to the audit. The context is
// detached from the request's cancellation: the metrics are already stored,
// so a client that disconnects must not cut the audit record short.
func publishAudit(r *http.Request, auditor AuditPublisher, metrics ...models.Metrics) {
	names := make([]string, len(metrics))
	for i := range metrics {
		names[i] = metrics[i].ID
	}
	auditor.Publish(context.WithoutCancel(r.Context()), audit.Event{
		TS:        time.Now().Unix(),
		Metrics:   names,
		IPAddress: clientIP(r),
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr // на случай, если порта нет
	}
	return host
}
