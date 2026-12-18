// Package compress holds the gzip logic shared by the agent and the server,
// so the compression level and error handling are defined in one place.
package compress

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"sync"
)

// Level is the gzip compression level shared by the agent and the server.
// BestSpeed is enough for small JSON payloads: the size gain of higher levels
// is negligible there, while the CPU cost is not.
const Level = gzip.BestSpeed

// writerPool reuses gzip writers: a new one allocates ~800 KB of DEFLATE
// tables even for a tiny payload, while Reset only clears its state.
// One pool serves one level, because Reset keeps the writer's level.
var writerPool = sync.Pool{
	New: func() any {
		// Level is a valid constant, so NewWriterLevel cannot fail here
		zw, _ := gzip.NewWriterLevel(io.Discard, Level)
		return zw
	},
}

// GetWriter returns a pooled gzip writer that writes to w.
// The caller must Close it and then return it with PutWriter exactly once:
// a writer put twice would be handed to two callers at the same time.
func GetWriter(w io.Writer) *gzip.Writer {
	zw := writerPool.Get().(*gzip.Writer)
	zw.Reset(w)
	return zw
}

// PutWriter returns zw to the pool; zw must not be used afterwards.
func PutWriter(zw *gzip.Writer) {
	zw.Reset(io.Discard) // drop the reference to the previous destination
	writerPool.Put(zw)
}

// Reader decompresses gzip data; get one with GetReader.
//
// It keeps its own bufio.Reader: gzip.Reader.Reset wraps a source that is not
// an io.ByteReader (a request body is not) in a new 4 KB bufio.Reader on
// every call, while a bufio.Reader passed in is used as is.
type Reader struct {
	br *bufio.Reader
	zr gzip.Reader
}

// Read reads decompressed data.
func (r *Reader) Read(p []byte) (int, error) {
	return r.zr.Read(p)
}

// readerPool reuses gzip readers: a new one allocates a 32 KB DEFLATE window
// and a 4 KB buffer, about 46 KB per request, while Reset keeps them.
// Profiling the server under load showed that this was half of all its
// allocations.
var readerPool = sync.Pool{
	New: func() any {
		return &Reader{br: bufio.NewReader(nil)}
	},
}

// GetReader returns a pooled reader that decompresses gzip data from r.
// If r does not start with a valid gzip header, GetReader puts the reader
// back itself and returns the error. Otherwise the caller must return it with
// PutReader exactly once: a reader put twice would be handed to two callers
// at the same time.
func GetReader(r io.Reader) (*Reader, error) {
	zr := readerPool.Get().(*Reader)
	zr.br.Reset(r)
	if err := zr.zr.Reset(zr.br); err != nil {
		PutReader(zr)
		return nil, err
	}
	return zr, nil
}

// PutReader returns r to the pool; r must not be used afterwards.
func PutReader(r *Reader) {
	r.br.Reset(nil) // drop the reference to the previous source
	readerPool.Put(r)
}

// Compress gzips data in one call; convenient for small request bodies.
// The buffer is not pooled: the returned slice aliases it.
func Compress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := GetWriter(&buf)
	defer PutWriter(zw)

	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
