// External test package: benchdata imports models, so an in-package test
// importing benchdata would be an import cycle.
package models_test

import (
	"strconv"
	"testing"

	"github.com/mailru/easyjson"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/benchdata"
	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
)

// batchSizes: one metric (POST /update/), one agent report, a large batch.
var batchSizes = []int{1, benchdata.AgentBatchSize, 500}

// BenchmarkMetricsListMarshal measures the easyjson encoding the agent does
// for every report and the snapshot does for every save.
func BenchmarkMetricsListMarshal(b *testing.B) {
	for _, n := range batchSizes {
		list := models.MetricsList(benchdata.Batch(n))
		b.Run("n="+strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := easyjson.Marshal(list); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkMetricsListUnmarshal measures the decoding of a batch body, as on
// POST /updates/ and when the snapshot is restored.
func BenchmarkMetricsListUnmarshal(b *testing.B) {
	for _, n := range batchSizes {
		data := benchdata.JSON(b, benchdata.Batch(n))
		b.Run("n="+strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				var list models.MetricsList
				if err := easyjson.Unmarshal(data, &list); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
