package handler

import (
	"bytes"
	"net/http"
	"sync"

	"github.com/mailru/easyjson"
)

// maxPooledBodyBuffer caps the buffers kept in bodyBufferPool. Request bodies
// are not limited in size (see README, known limits), so one huge request
// would otherwise keep its buffer in the pool for good.
const maxPooledBodyBuffer = 64 << 10

// bodyBufferPool reuses the buffers request bodies are read into. io.ReadAll
// starts at 512 bytes and grows by copying: ~4.6 KB of allocations for one
// agent batch, and a signed request used to be read twice.
var bodyBufferPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

func getBodyBuffer() *bytes.Buffer {
	return bodyBufferPool.Get().(*bytes.Buffer)
}

// putBodyBuffer returns buf to the pool; buf and every slice of its bytes
// must not be used afterwards. A nil buf is ignored, so a caller can defer
// it whatever readBody returned.
func putBodyBuffer(buf *bytes.Buffer) {
	if buf == nil || buf.Cap() > maxPooledBodyBuffer {
		return
	}
	buf.Reset()
	bodyBufferPool.Put(buf)
}

// verifiedBody is a request body WithSignature has already read to check its
// signature. It reads like any body, and readBody takes its bytes as they are
// instead of reading and copying them a second time.
type verifiedBody struct {
	bytes.Reader
	data []byte
}

func newVerifiedBody(data []byte) *verifiedBody {
	b := &verifiedBody{data: data}
	b.Reset(data)
	return b
}

func (*verifiedBody) Close() error { return nil }

// readBody returns the whole request body. With a non-nil buf the data lives
// in a pooled buffer: the caller must give it back with putBodyBuffer when
// done with data (defer putBodyBuffer(buf) is the usual way), and must not
// keep any slice of data after that. easyjson copies the strings it decodes,
// so a decoded request does not refer to data.
//
// The body must not have been read from before: a body already read by
// WithSignature is returned whole.
func readBody(r *http.Request) (data []byte, buf *bytes.Buffer, err error) {
	if vb, ok := r.Body.(*verifiedBody); ok {
		return vb.data, nil, nil
	}
	buf = getBodyBuffer()
	if _, err := buf.ReadFrom(r.Body); err != nil {
		putBodyBuffer(buf)
		return nil, nil, err
	}
	return buf.Bytes(), buf, nil
}

// decodeBody reads the request body with readBody and decodes it into v.
// It replaces easyjson.UnmarshalFromReader, which reads the body with
// io.ReadAll into a new slice on every call.
func decodeBody(r *http.Request, v easyjson.Unmarshaler) error {
	data, buf, err := readBody(r)
	defer putBodyBuffer(buf)
	if err != nil {
		return err
	}
	return easyjson.Unmarshal(data, v)
}
