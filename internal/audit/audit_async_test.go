package audit

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
)

// blockingObserver records events; while blocked, Notify waits for release
// or for its ctx, like an HTTP receiver that does not answer.
type blockingObserver struct {
	started chan struct{} // gets a value each time Notify is entered
	release chan struct{} // closed to let every Notify finish

	mu  sync.Mutex
	got []Event
}

func newBlockingObserver() *blockingObserver {
	return &blockingObserver{started: make(chan struct{}, 100), release: make(chan struct{})}
}

func (o *blockingObserver) Notify(ctx context.Context, e Event) error {
	o.started <- struct{}{}
	select {
	case <-o.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.got = append(o.got, e)
	return nil
}

func (o *blockingObserver) events() []Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]Event(nil), o.got...)
}

func eventN(n int) Event {
	return Event{TS: int64(n), Metrics: []string{"Alloc"}, IPAddress: "10.0.0.1"}
}

func closeAsync(t *testing.T, o *AsyncObserver) {
	t.Helper()
	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// The point of AsyncObserver: a hung receiver must not hold the handler.
func TestAsyncObserver_NotifyDoesNotWaitForHungObserver(t *testing.T) {
	inner := newBlockingObserver()
	o := NewAsyncObserver(inner, 10, zap.NewNop())
	defer func() { close(inner.release); closeAsync(t, o) }()

	start := time.Now()
	for i := range 5 {
		if err := o.Notify(context.Background(), eventN(i)); err != nil {
			t.Fatalf("Notify #%d: %v", i, err)
		}
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("Notify blocked for %v", d)
	}
}

func TestAsyncObserver_DeliversInOrderAndCloseDrainsQueue(t *testing.T) {
	inner := newBlockingObserver()
	close(inner.release) // a healthy receiver
	o := NewAsyncObserver(inner, 10, zap.NewNop())

	want := []Event{eventN(1), eventN(2), eventN(3)}
	for _, e := range want {
		if err := o.Notify(context.Background(), e); err != nil {
			t.Fatalf("Notify: %v", err)
		}
	}
	closeAsync(t, o) // returns only when the queue is delivered

	if got := inner.events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

func TestAsyncObserver_FullQueueDropsEvent(t *testing.T) {
	inner := newBlockingObserver()
	o := NewAsyncObserver(inner, 1, zap.NewNop())
	defer func() { close(inner.release); closeAsync(t, o) }()

	// the worker takes the first event and hangs on it ...
	if err := o.Notify(context.Background(), eventN(1)); err != nil {
		t.Fatalf("Notify #1: %v", err)
	}
	<-inner.started
	// ... the second one fills the queue of size 1 ...
	if err := o.Notify(context.Background(), eventN(2)); err != nil {
		t.Fatalf("Notify #2: %v", err)
	}
	// ... and the third has no room
	if err := o.Notify(context.Background(), eventN(3)); !errors.Is(err, errQueueFull) {
		t.Fatalf("expected errQueueFull, got %v", err)
	}
}

// On shutdown a hung receiver must not hold the process: Close gives up at
// the deadline and cancels the delivery in progress.
func TestAsyncObserver_CloseGivesUpAtDeadline(t *testing.T) {
	inner := newBlockingObserver() // never released
	o := NewAsyncObserver(inner, 10, zap.NewNop())
	for i := range 3 {
		if err := o.Notify(context.Background(), eventN(i)); err != nil {
			t.Fatalf("Notify: %v", err)
		}
	}
	<-inner.started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := o.Close(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Close took %v after its deadline", d)
	}
	if got := inner.events(); len(got) != 0 {
		t.Fatalf("expected nothing delivered, got %+v", got)
	}
	select {
	case <-o.done:
	default:
		t.Fatal("worker still running after Close returned")
	}
}

func TestAsyncObserver_NotifyAfterCloseReturnsError(t *testing.T) {
	inner := newBlockingObserver()
	close(inner.release)
	o := NewAsyncObserver(inner, 1, zap.NewNop())
	closeAsync(t, o)

	if err := o.Notify(context.Background(), testEvent); !errors.Is(err, errClosed) {
		t.Fatalf("expected errClosed, got %v", err)
	}
	closeAsync(t, o) // a second Close is safe
}

// Handlers publish concurrently while the server shuts down; run with -race.
func TestAsyncObserver_ConcurrentNotifyAndClose(t *testing.T) {
	inner := newBlockingObserver()
	close(inner.release)
	o := NewAsyncObserver(inner, 8, zap.NewNop())

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() { _ = o.Notify(context.Background(), eventN(i)) })
	}
	closeAsync(t, o)
	wg.Wait()
}
