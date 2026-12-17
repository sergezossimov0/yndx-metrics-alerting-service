package audit

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// recordingObserver remembers the events it got and returns err for each.
type recordingObserver struct {
	got []Event
	err error
}

func (o *recordingObserver) Notify(_ context.Context, e Event) error {
	o.got = append(o.got, e)
	return o.err
}

var testEvent = Event{TS: 1700000000, Metrics: []string{"Alloc", "PollCount"}, IPAddress: "192.168.0.42"}

func TestPublisher_NotifiesEveryObserver(t *testing.T) {
	p := NewPublisher(zap.NewNop())
	first, second := &recordingObserver{}, &recordingObserver{}
	p.Register(first)
	p.Register(second)

	p.Publish(context.Background(), testEvent)

	for i, o := range []*recordingObserver{first, second} {
		if !reflect.DeepEqual(o.got, []Event{testEvent}) {
			t.Fatalf("observer #%d: expected %+v, got %+v", i, []Event{testEvent}, o.got)
		}
	}
}

// A failing observer is logged and does not keep the event from the others.
func TestPublisher_FailingObserverDoesNotStopOthers(t *testing.T) {
	core, logs := observer.New(zapcore.ErrorLevel)
	p := NewPublisher(zap.New(core))
	failing := &recordingObserver{err: errors.New("sink down")}
	healthy := &recordingObserver{}
	p.Register(failing)
	p.Register(healthy)

	p.Publish(context.Background(), testEvent)

	if len(healthy.got) != 1 {
		t.Fatalf("expected the healthy observer to get the event, got %d events", len(healthy.got))
	}
	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("expected 1 error log entry, got %d", len(entries))
	}
	if got := entries[0].ContextMap()["error"]; got != "sink down" {
		t.Fatalf("expected logged error %q, got %v", "sink down", got)
	}
}

// With no observers the audit is disabled: Publish must be a safe no-op.
func TestPublisher_WithoutObserversIsNoop(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	p := NewPublisher(zap.New(core))

	p.Publish(context.Background(), testEvent)

	if logs.Len() != 0 {
		t.Fatalf("expected no log entries, got %d", logs.Len())
	}
}

// Publish runs from concurrent handlers; run with -race.
func TestPublisher_ConcurrentPublishAndRegister(t *testing.T) {
	p := NewPublisher(zap.NewNop())
	p.Register(&noopObserver{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			p.Register(&noopObserver{})
		}
	}()
	for range 50 {
		p.Publish(context.Background(), testEvent)
	}
	<-done
}

type noopObserver struct{}

func (noopObserver) Notify(context.Context, Event) error { return nil }

func TestEvent_JSONFieldNames(t *testing.T) {
	got := marshalEvent(t, testEvent)
	want := `{"ts":1700000000,"metrics":["Alloc","PollCount"],"ip_address":"192.168.0.42"}`
	if got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}
}
