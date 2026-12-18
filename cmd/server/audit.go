package main

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
)

const (
	// auditQueueSize is how many events may wait for the HTTP receiver; when
	// it is down for long, newer events are dropped instead of piling up.
	//
	// An agent sends one batch per report interval (10s by default), i.e.
	// 0.1 events/s. Even a hung receiver is drained at one event per
	// httpTimeout (3s), ~0.33/s, so a single agent never fills the queue; it
	// grows only with more than ~3 agents or a report interval under 3s. 256
	// events (~1.5 KB each, ~0.4 MB in all) cover a burst or a short outage:
	// about 6 minutes of 10 agents against a hung receiver. A longer outage
	// loses events with any size, the queue only delays it.
	auditQueueSize = 256
	// auditCloseTimeout bounds delivering the queued events on shutdown.
	// AsyncObserver.Close keeps it even when the receiver ignores
	// cancellation, so it is a hard bound: the whole shutdown takes at most
	// shutdownTimeout (in-flight requests) + closing the storage +
	// auditCloseTimeout, ~10s, in this order (the defers in main).
	auditCloseTimeout = 5 * time.Second
)

// newAuditPublisher registers an observer for every configured audit sink.
// With none configured the publisher has no observers and the audit is off.
// The returned close func releases the sinks and is never nil.
//
// The file sink is synchronous: an append to the page cache costs
// microseconds, and the record is in the file by the time the client gets
// its response. The HTTP sink is asynchronous: a slow or hung receiver must
// not hold the response, or the agent times out and resends the batch, which
// would count the counter deltas twice.
func newAuditPublisher(cfg *serverConfig, log *zap.Logger) (*audit.Publisher, func(), error) {
	auditLog := log.With(zap.String("component", "audit"))
	p := audit.NewPublisher(auditLog)
	var closers []func(context.Context) error

	if cfg.auditFile != "" {
		fo, err := audit.NewFileObserver(cfg.auditFile)
		if err != nil {
			return nil, nil, err
		}
		p.Register(fo)
		closers = append(closers, func(context.Context) error { return fo.Close() })
	}
	if cfg.auditURL != "" {
		ao := audit.NewAsyncObserver(audit.NewHTTPObserver(cfg.auditURL), auditQueueSize, auditLog)
		p.Register(ao)
		closers = append(closers, ao.Close)
	}

	closeAudit := func() {
		// the server's ctx is already cancelled here, so a fresh one is used
		ctx, cancel := context.WithTimeout(context.Background(), auditCloseTimeout)
		defer cancel()
		for _, c := range closers {
			if err := c(ctx); err != nil {
				auditLog.Error("failed to close audit sink", zap.Error(err))
			}
		}
	}

	auditLog.Info("audit configured",
		zap.Bool("file", cfg.auditFile != ""), zap.Bool("http", cfg.auditURL != ""))
	return p, closeAudit, nil
}
