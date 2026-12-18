package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

// auditFilePerm keeps the audit log private to the server's user: the events
// carry client IP addresses.
const auditFilePerm = 0o600

// permOpenToOthers are the mode bits of group and others. The audit file must
// have none of them; the owner's bits are not checked, so 0600 and 0700 pass.
const permOpenToOthers = 0o077

// FileObserver appends every event to a file as one JSON line.
type FileObserver struct {
	mu   sync.Mutex // handlers publish concurrently; one write per line
	file *os.File
}

// NewFileObserver opens path for appending, creating it if needed. Opening
// once at startup makes a bad path fail the server start instead of every
// request.
//
// The mode given to OpenFile applies only to a file it creates, so the mode
// of the opened file is checked: an existing file that group or others may
// access fails the start. The file is not chmod-ed: its mode is the
// operator's decision (e.g. a log collector reading it via the group), and
// changing it silently could break that.
func NewFileObserver(path string) (*FileObserver, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, auditFilePerm)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	// Stat the open file, not the path: it is the file the events go to
	if err := checkPrivate(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &FileObserver{file: f}, nil
}

func checkPrivate(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat audit file: %w", err)
	}
	if perm := info.Mode().Perm(); perm&permOpenToOthers != 0 {
		return fmt.Errorf("audit file %s has mode %04o, but it carries client IP addresses "+
			"and must not be accessible to group or others (chmod 600 %s)", f.Name(), perm, f.Name())
	}
	return nil
}

// Notify appends e to the file as one JSON line. It is safe for concurrent
// use: each event is written with a single Write under a lock, so lines from
// concurrent requests never interleave.
func (o *FileObserver) Notify(_ context.Context, e Event) error {
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("audit file: marshal event: %w", err)
	}
	line = append(line, '\n')

	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := o.file.Write(line); err != nil {
		return fmt.Errorf("audit file: write event: %w", err)
	}
	return nil
}

// Close closes the file. Call it after the HTTP server has stopped, so that
// no handler can still publish.
func (o *FileObserver) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.file.Close()
}
