// Package benchdata builds fixed, realistic payloads for benchmarks: the
// batch the agent sends to POST /updates/ and its JSON and gzip forms.
//
// Only tests import it. It depends on nothing but the model and the standard
// library, so the benchmarks of any package (compress and signature too) can
// use it without an import cycle. The values are fixed: the same input on
// every run keeps benchmark results comparable.
package benchdata

import (
	"bytes"
	"compress/gzip"
	"strconv"
	"testing"

	"github.com/mailru/easyjson"

	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

// runtimeGauges are the names collectOnce reports: runtime.MemStats fields
// plus RandomValue.
var runtimeGauges = []string{
	"Alloc", "BuckHashSys", "Frees", "GCCPUFraction", "GCSys", "HeapAlloc",
	"HeapIdle", "HeapInuse", "HeapObjects", "HeapReleased", "HeapSys", "LastGC",
	"Lookups", "MCacheInuse", "MCacheSys", "MSpanInuse", "MSpanSys", "Mallocs",
	"NextGC", "NumForcedGC", "NumGC", "OtherSys", "PauseTotalNs", "StackInuse",
	"StackSys", "Sys", "TotalAlloc", "RandomValue",
}

// systemGauges are the names collectSystemOnce reports, with two CPUs.
var systemGauges = []string{"TotalMemory", "FreeMemory", "CPUutilization1", "CPUutilization2"}

// AgentBatchSize is the number of metrics in AgentBatch.
const AgentBatchSize = 33

// AgentBatch returns one agent report: 28 runtime gauges, PollCount and the
// system gauges (TotalMemory, FreeMemory, CPUutilization1..2). Each call
// returns a new slice, so a benchmark may change it.
func AgentBatch() []models.Metrics {
	batch := make([]models.Metrics, 0, AgentBatchSize)
	for i, name := range runtimeGauges {
		batch = append(batch, gauge(name, i))
	}
	batch = append(batch, counter("PollCount", 5))
	for i, name := range systemGauges {
		batch = append(batch, gauge(name, len(runtimeGauges)+i))
	}
	return batch
}

// Batch returns n metrics. Up to AgentBatchSize it is a prefix of AgentBatch;
// beyond it the batch goes on with gauges named GaugeN, as if the agent
// reported more metrics.
func Batch(n int) []models.Metrics {
	batch := AgentBatch()
	if n <= len(batch) {
		return batch[:n]
	}
	for i := len(batch); i < n; i++ {
		batch = append(batch, gauge("Gauge"+strconv.Itoa(i), i))
	}
	return batch
}

// JSON returns batch as the JSON array the agent sends. It fails tb if the
// batch cannot be marshaled.
func JSON(tb testing.TB, batch []models.Metrics) []byte {
	tb.Helper()
	data, err := easyjson.Marshal(models.MetricsList(batch))
	if err != nil {
		tb.Fatalf("benchdata: marshal batch: %v", err)
	}
	return data
}

// Gzip compresses data at the level the agent uses (BestSpeed). It does not
// call package compress, so that compress can benchmark against this data.
// It fails tb if compression fails.
func Gzip(tb testing.TB, data []byte) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		tb.Fatalf("benchdata: gzip writer: %v", err)
	}
	if _, err := zw.Write(data); err != nil {
		tb.Fatalf("benchdata: gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		tb.Fatalf("benchdata: gzip close: %v", err)
	}
	return buf.Bytes()
}

// AgentBatchJSON is JSON(tb, AgentBatch()).
func AgentBatchJSON(tb testing.TB) []byte {
	tb.Helper()
	return JSON(tb, AgentBatch())
}

// AgentBatchGzip is Gzip(tb, AgentBatchJSON(tb)), the body of one agent request.
func AgentBatchGzip(tb testing.TB) []byte {
	tb.Helper()
	return Gzip(tb, AgentBatchJSON(tb))
}

// gauge gives every metric a different, non-round value, so the JSON looks
// like real float output and not like a run of small integers.
func gauge(name string, i int) models.Metrics {
	v := 1234567.125 * float64(i+1)
	return models.Metrics{ID: name, MType: models.Gauge, Value: &v}
}

func counter(name string, d int64) models.Metrics {
	return models.Metrics{ID: name, MType: models.Counter, Delta: &d}
}
