package audit

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func marshalEvent(t *testing.T, e Event) string {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	return string(b)
}

// readEvents parses every line of the file as one JSON event.
func readEvents(t *testing.T, path string) []Event {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open audit file: %v", err)
	}
	defer f.Close()

	var events []Event
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line %q is not a JSON event: %v", sc.Text(), err)
		}
		events = append(events, e)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read audit file: %v", err)
	}
	return events
}

func newFileObserver(t *testing.T, path string) *FileObserver {
	t.Helper()
	o, err := NewFileObserver(path)
	if err != nil {
		t.Fatalf("NewFileObserver: %v", err)
	}
	t.Cleanup(func() { _ = o.Close() })
	return o
}

func TestFileObserver_WritesOneJSONLinePerEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	o := newFileObserver(t, path)
	second := Event{TS: 1700000001, Metrics: []string{"Frees"}, IPAddress: "10.0.0.1"}

	for _, e := range []Event{testEvent, second} {
		if err := o.Notify(context.Background(), e); err != nil {
			t.Fatalf("Notify: %v", err)
		}
	}

	if got, want := readEvents(t, path), []Event{testEvent, second}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

// The task requires appending: a restart must not lose earlier records. The
// existing file is private (0600), so it is also the case an existing file is
// accepted.
func TestFileObserver_AppendsToExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	existing := marshalEvent(t, Event{TS: 1, Metrics: []string{"Old"}, IPAddress: "1.1.1.1"}) + "\n"
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	o := newFileObserver(t, path)
	if err := o.Notify(context.Background(), testEvent); err != nil {
		t.Fatalf("Notify: %v", err)
	}

	got := readEvents(t, path)
	if len(got) != 2 || got[0].Metrics[0] != "Old" || !reflect.DeepEqual(got[1], testEvent) {
		t.Fatalf("expected the old record followed by the new one, got %+v", got)
	}
}

func TestFileObserver_CreatesFilePrivateToOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	newFileObserver(t, path)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != auditFilePerm {
		t.Fatalf("expected permissions %o, got %o", auditFilePerm, perm)
	}
}

// The mode passed to OpenFile applies only when the file is created. An
// existing file open to group or others must fail the start instead of
// exposing client IP addresses, and must be left as it was.
func TestFileObserver_RejectsExistingFileOpenToOthers(t *testing.T) {
	for _, perm := range []os.FileMode{0o644, 0o640, 0o604, 0o620, 0o602} {
		t.Run(perm.String(), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "audit.log")
			const content = "earlier record\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			// set explicitly: WriteFile's mode is filtered by umask
			if err := os.Chmod(path, perm); err != nil {
				t.Fatal(err)
			}

			o, err := NewFileObserver(path)
			if err == nil {
				_ = o.Close()
				t.Fatalf("expected error for an existing file with mode %o", perm)
			}
			if !strings.Contains(err.Error(), "chmod 600") {
				t.Fatalf("expected the error to say how to fix it, got %v", err)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != perm {
				t.Fatalf("expected the mode to stay %o, got %o", perm, got)
			}
			if b, _ := os.ReadFile(path); string(b) != content {
				t.Fatalf("expected the file to stay unchanged, got %q", b)
			}
		})
	}
}

func TestFileObserver_BadPathReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dir", "audit.log")
	if _, err := NewFileObserver(path); err == nil {
		t.Fatal("expected error for a path in a missing directory")
	}
}

// Concurrent handlers must not interleave lines; run with -race.
func TestFileObserver_ConcurrentNotifyKeepsLinesWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	o := newFileObserver(t, path)

	const n = 100
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if err := o.Notify(context.Background(), testEvent); err != nil {
				t.Errorf("Notify: %v", err)
			}
		})
	}
	wg.Wait()

	if got := readEvents(t, path); len(got) != n {
		t.Fatalf("expected %d events, got %d", n, len(got))
	}
}

func TestFileObserver_NotifyAfterCloseReturnsError(t *testing.T) {
	o, err := NewFileObserver(filepath.Join(t.TempDir(), "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := o.Notify(context.Background(), testEvent); err == nil {
		t.Fatal("expected error after Close")
	}
}
