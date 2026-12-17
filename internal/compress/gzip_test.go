package compress

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
)

func TestCompress_RoundTripsThroughGetReader(t *testing.T) {
	want := []byte(`{"id":"Alloc","type":"gauge","value":1.5}`)

	compressed, err := Compress(want)
	if err != nil {
		t.Fatalf("unexpected error compressing: %v", err)
	}

	zr, err := GetReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("unexpected error creating reader: %v", err)
	}
	defer PutReader(zr)

	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("unexpected error decompressing: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestCompress_OutputIsReadableByStandardGzip(t *testing.T) {
	want := []byte("payload")

	compressed, err := Compress(want)
	if err != nil {
		t.Fatalf("unexpected error compressing: %v", err)
	}

	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("expected valid gzip stream, got error: %v", err)
	}
	defer zr.Close()

	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("unexpected error decompressing: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestCompress_EmptyInputProducesValidStream(t *testing.T) {
	compressed, err := Compress(nil)
	if err != nil {
		t.Fatalf("unexpected error compressing: %v", err)
	}

	zr, err := GetReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("expected valid gzip stream, got error: %v", err)
	}
	defer PutReader(zr)

	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("unexpected error decompressing: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty output, got %q", got)
	}
}

func TestGetReader_ReturnsErrorOnNonGzipInput(t *testing.T) {
	if _, err := GetReader(bytes.NewReader([]byte("not gzip"))); err == nil {
		t.Fatal("expected error for non-gzip input, got nil")
	}
}

// decompressPooled reads data whole through a reader from the pool.
func decompressPooled(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := GetReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("unexpected error creating reader: %v", err)
	}
	defer PutReader(zr)
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("unexpected error decompressing: %v", err)
	}
	return got
}

// A failed GetReader puts its reader back itself; the pool must still hand
// out readers that work.
func TestGetReader_WorksAfterInvalidInput(t *testing.T) {
	for round := 0; round < 3; round++ {
		if _, err := GetReader(bytes.NewReader([]byte("not gzip"))); err == nil {
			t.Fatalf("round %d: expected error for non-gzip input", round)
		}
		want := fmt.Sprintf("payload %d", round)
		compressed, err := Compress([]byte(want))
		if err != nil {
			t.Fatal(err)
		}
		if got := decompressPooled(t, compressed); string(got) != want {
			t.Fatalf("round %d: expected %q, got %q", round, want, got)
		}
	}
}

// A reused reader must not carry anything over from the previous stream:
// neither buffered input nor decompressor state. Bodies of different sizes,
// including an empty one, go through the pool in turn.
func TestGetReader_ReusedReaderReadsOnlyNewSource(t *testing.T) {
	bodies := []string{
		strings.Repeat(`{"id":"Alloc","type":"gauge","value":1.5},`, 200), // larger than the 4 KB buffer
		"short",
		"",
		"another short body",
	}
	for round := 0; round < 3; round++ {
		for i, want := range bodies {
			compressed, err := Compress([]byte(want))
			if err != nil {
				t.Fatal(err)
			}
			if got := decompressPooled(t, compressed); string(got) != want {
				t.Fatalf("round %d, body %d: expected %d bytes, got %d", round, i, len(want), len(got))
			}
		}
	}
}

// A truncated stream is an error, and the reader that hit it is fine to reuse.
func TestGetReader_TruncatedStreamIsErrorAndReaderIsReusable(t *testing.T) {
	compressed, err := Compress([]byte(strings.Repeat("metric ", 100)))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := GetReader(bytes.NewReader(compressed[:len(compressed)/2]))
	if err != nil {
		t.Fatalf("unexpected error creating reader: %v", err)
	}
	if _, err := io.ReadAll(zr); err == nil {
		t.Fatal("expected error for a truncated stream")
	}
	PutReader(zr)

	want := "after truncated"
	compressed, err = Compress([]byte(want))
	if err != nil {
		t.Fatal(err)
	}
	if got := decompressPooled(t, compressed); string(got) != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestGetReader_ConcurrentUseIsIsolated(t *testing.T) {
	const workers, rounds = 8, 50
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				want := []byte(strings.Repeat(fmt.Sprintf("w%d-r%d;", w, r), 20+w))
				compressed, err := Compress(want)
				if err != nil {
					errs <- err
					return
				}
				zr, err := GetReader(bytes.NewReader(compressed))
				if err != nil {
					errs <- fmt.Errorf("worker %d: %w", w, err)
					return
				}
				got, err := io.ReadAll(zr)
				PutReader(zr)
				if err != nil {
					errs <- fmt.Errorf("worker %d: %w", w, err)
					return
				}
				if !bytes.Equal(got, want) {
					errs <- fmt.Errorf("worker %d: expected %q, got %q", w, want, got)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestGetWriter_UsesSharedLevelAfterReuse(t *testing.T) {
	// the gzip header records the compression level: XFL byte 4 means BestSpeed.
	// Several rounds make sure a writer taken back from the pool keeps the level.
	const xflOffset, xflBestSpeed = 8, 4
	for round := 0; round < 3; round++ {
		var buf bytes.Buffer
		zw := GetWriter(&buf)
		if _, err := zw.Write([]byte("payload")); err != nil {
			t.Fatalf("round %d: unexpected error writing: %v", round, err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("round %d: unexpected error closing: %v", round, err)
		}
		PutWriter(zw)

		if got := buf.Bytes()[xflOffset]; got != xflBestSpeed {
			t.Fatalf("round %d: expected XFL=%d (BestSpeed), got %d", round, xflBestSpeed, got)
		}
	}
}

func TestGetWriter_ReusedWriterWritesOnlyToNewDestination(t *testing.T) {
	var first bytes.Buffer
	zw := GetWriter(&first)
	if _, err := zw.Write([]byte("first")); err != nil {
		t.Fatalf("unexpected error writing: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("unexpected error closing: %v", err)
	}
	PutWriter(zw)
	firstLen := first.Len()

	var second bytes.Buffer
	zw = GetWriter(&second)
	if _, err := zw.Write([]byte("second")); err != nil {
		t.Fatalf("unexpected error writing: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("unexpected error closing: %v", err)
	}
	PutWriter(zw)

	if first.Len() != firstLen {
		t.Fatalf("expected the previous destination to stay untouched, it grew from %d to %d bytes", firstLen, first.Len())
	}
	zr, err := GetReader(&second)
	if err != nil {
		t.Fatalf("expected valid gzip stream, got error: %v", err)
	}
	defer PutReader(zr)
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("unexpected error decompressing: %v", err)
	}
	if string(got) != "second" {
		t.Fatalf("expected %q, got %q", "second", got)
	}
}

func TestCompress_ConcurrentCallsDoNotMixData(t *testing.T) {
	// if a writer were handed to two callers at once, some outputs would be
	// corrupted or contain another caller's data
	const workers, iterations = 8, 200

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				want := []byte(fmt.Sprintf(`{"worker":%d,"iteration":%d}`, w, i))
				compressed, err := Compress(want)
				if err != nil {
					errs <- fmt.Errorf("worker %d: compress: %w", w, err)
					return
				}
				// the standard reader, so the check does not depend on the reader pool
				zr, err := gzip.NewReader(bytes.NewReader(compressed))
				if err != nil {
					errs <- fmt.Errorf("worker %d: reader: %w", w, err)
					return
				}
				got, err := io.ReadAll(zr)
				if err != nil {
					errs <- fmt.Errorf("worker %d: decompress: %w", w, err)
					return
				}
				if !bytes.Equal(got, want) {
					errs <- fmt.Errorf("worker %d: expected %q, got %q", w, want, got)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
}

func BenchmarkCompress(b *testing.B) {
	payload := []byte(`{"id":"HeapAlloc","type":"gauge","value":2539408}`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Compress(payload); err != nil {
			b.Fatal(err)
		}
	}
}
