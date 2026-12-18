// Package audit implements the audit of received metrics with the Observer
// pattern: Publisher is the subject, the audit sinks (file, HTTP) are
// observers registered with it. Neither side knows how the other works.
package audit

import (
	"context"
	"sync"

	"go.uber.org/zap"
)

// Event is one audit record: which metrics a client sent and when.
type Event struct {
	TS        int64    `json:"ts"`         // unix timestamp of the event, seconds
	Metrics   []string `json:"metrics"`    // names of the received metrics
	IPAddress string   `json:"ip_address"` // IP address of the client
}

// Observer is an audit sink that receives every published event.
//
// Notify should return soon after ctx is cancelled. This is a recommendation,
// not something callers may rely on: AsyncObserver keeps its Close deadline
// even with an observer that ignores ctx.
type Observer interface {
	Notify(ctx context.Context, e Event) error
}

// Publisher keeps the registered observers and passes each event to all of
// them. With no observers Publish does nothing, which is how the audit is
// disabled: callers never need a nil check.
type Publisher struct {
	mu        sync.RWMutex
	observers []Observer
	log       *zap.Logger
}

// NewPublisher returns a Publisher with no observers; add them with Register.
// log receives the errors observers return from Notify.
func NewPublisher(log *zap.Logger) *Publisher {
	return &Publisher{log: log}
}

// Register subscribes o to all events published after the call.
func (p *Publisher) Register(o Observer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.observers = append(p.observers, o)
}

// Publish notifies every observer in registration order. A failing observer
// does not stop the others, and its error is only logged: the audit must not
// change the outcome of the request that produced the event.
func (p *Publisher) Publish(ctx context.Context, e Event) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, o := range p.observers {
		if err := o.Notify(ctx, e); err != nil {
			p.log.Error("audit event not delivered", zap.Error(err))
		}
	}
}
