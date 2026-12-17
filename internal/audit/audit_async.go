package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

var errClosed = errors.New("audit observer is closed")

// dropLogInterval bounds how often drops on a full queue are logged. While
// the receiver is down every request finds the queue full; a log line per
// dropped event would make the log as fast as the traffic, with no more
// information than one line with a count.
const dropLogInterval = 10 * time.Second

// AsyncObserver decouples a slow observer from the publisher. Notify only
// puts the event into a bounded queue and returns; one worker goroutine
// passes the queued events to the wrapped observer in order.
//
// The audit must never slow down or block the request that produced the
// event, so a full queue drops the event instead of waiting. Drops are
// counted and logged here, at most once per dropLogInterval: the first drop
// at once, then the count of the drops since the last line.
type AsyncObserver struct {
	inner Observer
	log   *zap.Logger

	mu     sync.RWMutex // guards closed against sending on a closed queue
	closed bool
	queue  chan Event

	workerCtx  context.Context // cancelled when Close runs out of time; stops the worker
	cancelWork context.CancelFunc
	done       chan struct{} // closed when the worker has exited

	dropped     atomic.Int64     // drops on a full queue not logged yet
	lastDropLog atomic.Int64     // unix nanos of the last drop log line, 0 if none yet
	now         func() time.Time // the clock of the drop log; tests replace it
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
		now:        time.Now,
	}
	go o.work()
	return o
}

// Notify enqueues e without waiting for its delivery. The ctx of the request
// is not used: delivery happens later, after the request has finished.
//
// When the queue is full, e is dropped and Notify still returns nil: the
// drop is already counted and logged by AsyncObserver, rate-limited. An
// error would make the publisher log every dropped event once more.
func (o *AsyncObserver) Notify(_ context.Context, e Event) error {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if o.closed {
		return errClosed
	}
	select {
	case o.queue <- e:
	default:
		o.dropped.Add(1)
		o.logDrops()
	}
	return nil
}

// logDrops writes the drops counted so far, unless a line was written less
// than dropLogInterval ago: then they stay counted for the next line.
func (o *AsyncObserver) logDrops() {
	now := o.now().UnixNano()
	last := o.lastDropLog.Load()
	if last != 0 && now-last < int64(dropLogInterval) {
		return
	}
	// of concurrent callers only one writes the line; the others' drops are
	// counted already and go into it or into the next one
	if !o.lastDropLog.CompareAndSwap(last, now) {
		return
	}
	if n := o.dropped.Swap(0); n > 0 {
		o.log.Error("audit events dropped: queue is full",
			zap.Int64("count", n), zap.Duration("log_interval", dropLogInterval))
	}
}

func (o *AsyncObserver) work() {
	defer close(o.done)
	for {
		// once Close gave up, the rest of the queue is Close's: it drops and
		// counts the events, so the worker must not take any more of them
		if o.workerCtx.Err() != nil {
			return
		}
		e, ok := <-o.queue // never blocks for good: Close closes the queue before cancelling
		if !ok {
			return
		}
		// An event taken just as Close gives up goes out with a cancelled
		// ctx. A receiver that honours ctx fails it, and it is logged here as
		// not delivered; one that ignores ctx may still deliver it. Either way
		// Close does not count it, so every event is reported once
		if err := o.inner.Notify(o.workerCtx, e); err != nil {
			o.log.Error("audit event not delivered", zap.Error(err))
		}
	}
}

// Close stops accepting events and waits until the queued ones are
// delivered or ctx expires, whichever comes first.
//
// The contract on the deadline: Close returns when ctx expires, with an
// error that wraps ctx's error, whatever the wrapped observer does. The
// delivery in progress is asked to stop by cancelling its ctx, but Close
// does not wait for it: the Observer interface does not promise to honour
// cancellation, and a receiver that ignores it would hold Close as long as
// it likes. Such a receiver outlives Close; the worker exits once its
// Notify returns (or with the process). The events still queued are dropped
// and counted in one log entry; they never reach the receiver.
//
// So the deadline bounds the wait, not the stop of the receiver. Close is
// safe to call more than once.
func (o *AsyncObserver) Close(ctx context.Context) error {
	o.mu.Lock()
	if !o.closed {
		o.closed = true
		close(o.queue)
	}
	o.mu.Unlock()

	// no Notify can count a drop any more: report what the rate limit held back
	if n := o.dropped.Swap(0); n > 0 {
		o.log.Error("audit events dropped: queue is full", zap.Int64("count", n))
	}

	select {
	case <-o.done:
		return nil
	case <-ctx.Done():
		// select picks at random when both cases are ready, e.g. a repeated
		// Close or a worker that finishes right at the deadline. A finished
		// worker wins over an expired ctx: everything was delivered, so this
		// is no error
		select {
		case <-o.done:
			return nil
		default:
		}
		o.cancelWork()
		// The queue is closed, so this drains what is left and ends at
		// once. The worker takes no more events after the cancel, except at
		// most one it was already taking: that one fails with the cancelled
		// ctx and is logged by the worker instead.
		dropped := 0
		for range o.queue {
			dropped++
		}
		if dropped > 0 {
			o.log.Error("audit events dropped on shutdown", zap.Int("count", dropped))
		}
		return fmt.Errorf("audit queue not drained: %w", ctx.Err())
	}
}
