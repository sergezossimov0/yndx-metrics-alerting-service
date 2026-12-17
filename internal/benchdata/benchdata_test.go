package benchdata

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"

	"github.com/mailru/easyjson"
	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

func TestAgentBatch_HasAgentShape(t *testing.T) {
	batch := AgentBatch()
	if len(batch) != AgentBatchSize {
		t.Fatalf("expected %d metrics, got %d", AgentBatchSize, len(batch))
	}

	counters := 0
	seen := make(map[string]bool, len(batch))
	for _, m := range batch {
		if seen[m.ID] {
			t.Fatalf("duplicate metric %q", m.ID)
		}
		seen[m.ID] = true
		switch m.MType {
		case models.Gauge:
			if m.Value == nil || m.Delta != nil {
				t.Fatalf("gauge %q must have only Value", m.ID)
			}
		case models.Counter:
			counters++
			if m.Delta == nil || m.Value != nil {
				t.Fatalf("counter %q must have only Delta", m.ID)
			}
		default:
			t.Fatalf("metric %q has unknown type %q", m.ID, m.MType)
		}
	}
	if counters != 1 || !seen["PollCount"] {
		t.Fatalf("expected PollCount as the only counter, got %d counters", counters)
	}
}

func TestBatch_SizesAndUniqueNames(t *testing.T) {
	for _, n := range []int{1, AgentBatchSize, 500} {
		batch := Batch(n)
		if len(batch) != n {
			t.Fatalf("Batch(%d): got %d metrics", n, len(batch))
		}
		seen := make(map[string]bool, n)
		for _, m := range batch {
			if seen[m.ID] {
				t.Fatalf("Batch(%d): duplicate metric %q", n, m.ID)
			}
			seen[m.ID] = true
		}
	}
}

// The data must be the same on every call, or benchmark runs are not comparable.
func TestAgentBatchJSON_IsStable(t *testing.T) {
	if !bytes.Equal(AgentBatchJSON(), AgentBatchJSON()) {
		t.Fatal("AgentBatchJSON differs between calls")
	}
}

func TestAgentBatchGzip_RoundTrip(t *testing.T) {
	zr, err := gzip.NewReader(bytes.NewReader(AgentBatchGzip()))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}

	var got models.MetricsList
	if err := easyjson.Unmarshal(data, &got); err != nil {
		t.Fatalf("decompressed body is not a metrics list: %v", err)
	}
	if len(got) != AgentBatchSize {
		t.Fatalf("expected %d metrics after round trip, got %d", AgentBatchSize, len(got))
	}
}
