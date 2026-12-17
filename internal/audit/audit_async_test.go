package audit

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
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

// fillQueue makes the next Notify find the queue full: the worker takes the
// first event and hangs on it, the second fills the queue of size 1.
func fillQueue(t *testing.T, o *AsyncObserver, inner *blockingObserver) {
	t.Helper()
	if err := o.Notify(context.Background(), eventN(1)); err != nil {
		t.Fatalf("Notify #1: %v", err)
	}
	<-inner.started
	if err := o.Notify(context.Background(), eventN(2)); err != nil {
		t.Fatalf("Notify #2: %v", err)
	}
}

func dropLogCounts(logs *observer.ObservedLogs) []int64 {
	var counts []int64
	for _, e := range logs.FilterMessage("audit events dropped: queue is full").All() {
		counts = append(counts, e.ContextMap()["count"].(int64))
	}
	return counts
}

// A full queue drops the event, never delivers it, and Notify does not
// report it as an error: AsyncObserver logs the drop itself.
func TestAsyncObserver_FullQueueDropsEvent(t *testing.T) {
	core, logs := observer.New(zapcore.ErrorLevel)
	inner := newBlockingObserver()
	o := NewAsyncObserver(inner, 1, zap.New(core))
	fillQueue(t, o, inner)

	if err := o.Notify(context.Background(), eventN(3)); err != nil {
		t.Fatalf("expected a drop to return nil (it is logged here), got %v", err)
	}
	if got := dropLogCounts(logs); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("expected the first drop logged at once, got counts %v", got)
	}

	close(inner.release)
	closeAsync(t, o)
	got := inner.events()
	if len(got) != 2 || got[0].TS != 1 || got[1].TS != 2 {
		t.Fatalf("expected only events 1 and 2 delivered, got %+v", got)
	}
}

// With the receiver down every request finds the queue full. The log must
// not get a line per drop: the first drop is logged at once, the following
// ones as one count per dropLogInterval, and Close logs what is left.
func TestAsyncObserver_DropsAreLoggedAsCountsAtMostOncePerInterval(t *testing.T) {
	core, logs := observer.New(zapcore.ErrorLevel)
	inner := newBlockingObserver()
	o := NewAsyncObserver(inner, 1, zap.New(core))
	clock := time.Unix(1_000_000, 0)
	o.now = func() time.Time { return clock } // set before any drop; read by Notify only
	fillQueue(t, o, inner)

	drop := func(n int) {
		t.Helper()
		for range n {
			if err := o.Notify(context.Background(), eventN(9)); err != nil {
				t.Fatalf("Notify: %v", err)
			}
		}
	}

	drop(100) // the 1st is logged, 99 are held back
	if got := dropLogCounts(logs); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("expected one line for 100 drops within the interval, got counts %v", got)
	}

	clock = clock.Add(dropLogInterval - time.Nanosecond)
	drop(1) // still within the interval
	if got := dropLogCounts(logs); len(got) != 1 {
		t.Fatalf("expected no line before the interval passed, got counts %v", got)
	}

	clock = clock.Add(time.Nanosecond)
	drop(1) // the interval has passed: 99 + 1 + 1 held back
	if got := dropLogCounts(logs); !reflect.DeepEqual(got, []int64{1, 101}) {
		t.Fatalf("expected a line with the count since the last one, got counts %v", got)
	}

	drop(5)
	close(inner.release)
	closeAsync(t, o) // reports the 5 held back
	if got := dropLogCounts(logs); !reflect.DeepEqual(got, []int64{1, 101, 5}) {
		t.Fatalf("expected Close to log the drops held back, got counts %v", got)
	}
}

// Many handlers drop at once; every drop must be counted exactly once.
// Run with -race.
func TestAsyncObserver_ConcurrentDropsAreCountedOnce(t *testing.T) {
	core, logs := observer.New(zapcore.ErrorLevel)
	inner := newBlockingObserver()
	o := NewAsyncObserver(inner, 1, zap.New(core))
	fillQueue(t, o, inner)

	const drops = 1000
	var wg sync.WaitGroup
	for range drops {
		wg.Go(func() { _ = o.Notify(context.Background(), eventN(9)) })
	}
	wg.Wait()
	close(inner.release)
	closeAsync(t, o)

	var sum int64
	for _, n := range dropLogCounts(logs) {
		sum += n
	}
	if sum != drops {
		t.Fatalf("expected %d drops in the log, got %d", drops, sum)
	}
}

// On shutdown a hung receiver must not hold the process: Close gives up at
// the deadline and cancels the delivery in progress. This receiver honours
// ctx; for one that does not, see CloseKeepsDeadlineWhenObserverIgnoresCtx.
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
	// Close does not wait for the worker any more, but with a receiver that
	// honours ctx the cancelled delivery ends and the worker exits right after
	select {
	case <-o.done:
	case <-time.After(time.Second):
		t.Fatal("worker still running long after Close returned")
	}
}

// When the worker has finished, everything was delivered: Close returns nil
// even if its ctx has expired too. select alone would pick one of the two
// ready cases at random and report a false "not drained" about half of the
// time, so the outcome is checked many times.
func TestAsyncObserver_CloseAfterDeliveryIgnoresExpiredCtx(t *testing.T) {
	inner := newBlockingObserver()
	close(inner.release)
	o := NewAsyncObserver(inner, 10, zap.NewNop())
	if err := o.Notify(context.Background(), eventN(1)); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	closeAsync(t, o) // the event is delivered, the worker has exited

	expired, cancel := context.WithCancel(context.Background())
	cancel()
	for i := range 100 {
		if err := o.Close(expired); err != nil {
			t.Fatalf("Close #%d with an expired ctx after full delivery: %v", i+1, err)
		}
	}
	if got := inner.events(); len(got) != 1 {
		t.Fatalf("expected the event delivered once, got %+v", got)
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

// stubbornObserver ignores ctx: Notify returns only when unblock is closed.
// The Observer interface does not promise to honour cancellation, so
// AsyncObserver must keep its Close deadline even with such a receiver.
type stubbornObserver struct {
	started chan struct{} // gets a value each time Notify is entered
	unblock chan struct{} // closed to let every Notify finish
	ended   chan struct{} // gets a value each time Notify returns

	mu  sync.Mutex
	got []Event
}

func newStubbornObserver() *stubbornObserver {
	return &stubbornObserver{
		started: make(chan struct{}, 100),
		unblock: make(chan struct{}),
		ended:   make(chan struct{}, 100),
	}
}

func (o *stubbornObserver) Notify(_ context.Context, e Event) error {
	o.started <- struct{}{}
	<-o.unblock
	o.mu.Lock()
	o.got = append(o.got, e)
	o.mu.Unlock()
	o.ended <- struct{}{}
	return nil
}

func (o *stubbornObserver) events() []Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]Event(nil), o.got...)
}

// closeWithin runs Close and fails the test if it does not return within
// limit, instead of hanging the whole test run. It returns the moment Close
// returned, to be compared with ctx's deadline itself: a duration counted
// from a start taken after the ctx was made would come out shorter than the
// timeout and fail the "not before the deadline" check now and then.
func closeWithin(ctx context.Context, t *testing.T, o *AsyncObserver, limit time.Duration) (time.Time, error) {
	t.Helper()
	type result struct {
		err error
		at  time.Time
	}
	res := make(chan result, 1)
	go func() {
		err := o.Close(ctx)
		res <- result{err, time.Now()}
	}()
	select {
	case r := <-res:
		return r.at, r.err
	case <-time.After(limit):
		t.Fatalf("Close did not return within %v", limit)
		return time.Time{}, nil
	}
}

// The contract on the deadline (review 6, remarks 2 and 7). One event is
// queued and the receiver holds Notify past the deadline, ignoring ctx.
// Expected, stated before running:
//   - Close returns at the deadline, not when the receiver lets go, with an
//     error that wraps context.DeadlineExceeded;
//   - the queue takes no more events: Notify returns errClosed;
//   - the receiver outlives Close: the worker is still running when Close
//     returns and exits only once Notify returns on its own.
//
// The deadline is 100ms instead of the server's 5s: the behaviour is under
// test, not the constant.
func TestAsyncObserver_CloseKeepsDeadlineWhenObserverIgnoresCtx(t *testing.T) {
	inner := newStubbornObserver()
	o := NewAsyncObserver(inner, 10, zap.NewNop())
	if err := o.Notify(context.Background(), eventN(1)); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	<-inner.started // the event is in delivery

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	deadline, _ := ctx.Deadline()
	returned, err := closeWithin(ctx, t, o, 2*time.Second)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
	if late := returned.Sub(deadline); late < 0 || late > 500*time.Millisecond {
		t.Fatalf("expected Close to return at its deadline, returned %v after it", late)
	}
	if err := o.Notify(context.Background(), eventN(2)); !errors.Is(err, errClosed) {
		t.Fatalf("expected errClosed after Close, got %v", err)
	}
	select {
	case <-o.done:
		t.Fatal("the worker cannot have exited: the receiver still holds Notify")
	default:
	}

	close(inner.unblock) // the receiver lets go on its own
	select {
	case <-o.done:
	case <-time.After(time.Second):
		t.Fatal("the worker did not exit after Notify returned")
	}
	if got := inner.events(); len(got) != 1 || !reflect.DeepEqual(got[0], eventN(1)) {
		// it ignored the cancellation, so it did finish the delivery
		t.Fatalf("expected the receiver to have finished event 1, got %+v", got)
	}
}

// Events still queued at the deadline are dropped: never passed to the
// receiver, and counted in one log entry by Close itself, because with a
// hung receiver the worker may never get to log them.
func TestAsyncObserver_CloseDropsAndCountsQueuedEventsAtDeadline(t *testing.T) {
	core, logs := observer.New(zapcore.ErrorLevel)
	inner := newStubbornObserver()
	o := NewAsyncObserver(inner, 10, zap.New(core))
	for i := range 4 {
		if err := o.Notify(context.Background(), eventN(i)); err != nil {
			t.Fatalf("Notify: %v", err)
		}
	}
	<-inner.started // event 0 is in delivery, events 1-3 wait in the queue

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := closeWithin(ctx, t, o, 2*time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}

	dropped := logs.FilterMessage("audit events dropped on shutdown").All()
	if len(dropped) != 1 {
		t.Fatalf("expected one dropped-events log entry by Close, got %d", len(dropped))
	}
	if got := dropped[0].ContextMap()["count"]; got != int64(3) {
		t.Fatalf("expected 3 dropped events, got %v", got)
	}

	close(inner.unblock)
	<-o.done
	if got := inner.events(); len(got) != 1 {
		t.Fatalf("expected only the event in delivery to reach the receiver, got %+v", got)
	}
}
