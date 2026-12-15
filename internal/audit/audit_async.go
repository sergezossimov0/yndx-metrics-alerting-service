package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"go.uber.org/zap"
)

var (
	errQueueFull = errors.New("audit queue is full, event dropped")
	errClosed    = errors.New("audit observer is closed")
)

// AsyncObserver decouples a slow observer from the publisher. Notify only
// puts the event into a bounded queue and returns; one worker goroutine
// passes the queued events to the wrapped observer in order.
//
// The audit must never slow down or block the request that produced the
// event, so a full queue drops the event instead of waiting.
type AsyncObserver struct {
	inner Observer
	log   *zap.Logger

	mu     sync.RWMutex // guards closed against sending on a closed queue
	closed bool
	queue  chan Event

	workerCtx  context.Context // cancelled when Close runs out of time
	cancelWork context.CancelFunc
	done       chan struct{} // closed when the worker has exited
}

// NewAsyncObserver starts the worker. queueSize is the number of events that
// may wait for delivery; it must be positive.
func NewAsyncObserver(inner Observer, queueSize int, log *zap.Logger) *AsyncObserver {
	ctx, cancel := context.WithCancel(context.Background())
	o := &AsyncObserver{
		inner:      inner,
		log:        log,
		queue:      make(chan Event, queueSize),
		workerCtx:  ctx,
		cancelWork: cancel,
		done:       make(chan struct{}),
	}
	go o.work()
	return o
}

// Notify enqueues e without waiting for its delivery. The ctx of the request
// is not used: delivery happens later, after the request has finished.
func (o *AsyncObserver) Notify(_ context.Context, e Event) error {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if o.closed {
		return errClosed
	}
	select {
	case o.queue <- e:
		return nil
	default:
		return errQueueFull
	}
}

func (o *AsyncObserver) work() {
	defer close(o.done)
	dropped := 0
	for e := range o.queue {
		// after Close gave up, skip the rest instead of failing them one by one
		if o.workerCtx.Err() != nil {
			dropped++
			continue
		}
		if err := o.inner.Notify(o.workerCtx, e); err != nil {
			o.log.Error("audit event not delivered", zap.Error(err))
		}
	}
	if dropped > 0 {
		o.log.Error("audit events dropped on shutdown", zap.Int("count", dropped))
	}
}

// Close stops accepting events and waits until the queued ones are
// delivered. When ctx expires first, the delivery in progress is cancelled,
// the rest of the queue is dropped and ctx's error is returned. Close is
// safe to call more than once.
func (o *AsyncObserver) Close(ctx context.Context) error {
	o.mu.Lock()
	if !o.closed {
		o.closed = true
		close(o.queue)
	}
	o.mu.Unlock()

	select {
	case <-o.done:
		return nil
	case <-ctx.Done():
		o.cancelWork()
		<-o.done // the worker only skips the rest now, so this is quick
		return fmt.Errorf("audit queue not drained: %w", ctx.Err())
	}
}
