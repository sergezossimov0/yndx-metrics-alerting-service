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

// FileObserver appends every event to a file as one JSON line.
type FileObserver struct {
	mu   sync.Mutex // handlers publish concurrently; one write per line
	file *os.File
}

// NewFileObserver opens path for appending, creating it if needed. Opening
// once at startup makes a bad path fail the server start instead of every
// request.
func NewFileObserver(path string) (*FileObserver, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, auditFilePerm)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	return &FileObserver{file: f}, nil
}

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
