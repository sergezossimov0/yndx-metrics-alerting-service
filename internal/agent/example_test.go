package agent_test

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/mailru/easyjson"
	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/agent"
	models "github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/model"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/repository"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/signature"
)

// batchInfo is what the test server saw in the first batch of the agent.
type batchInfo struct {
	method, path    string
	contentType     string
	contentEncoding string
	signatureValid  bool
	types           map[string]string // metric name -> type
}

// The agent polls metrics into a local store and reports them to the server
// as one gzip-compressed JSON batch, POST /updates/, signed with the key.
// Here the "server" is a test server that decodes the first batch; metric
// values differ from run to run, so only stable facts are printed.
func ExampleAgent_Run() {
	const key = "secret"

	first := make(chan batchInfo, 1)
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The agent sends the body compressed but signs it uncompressed,
		// so the signature is checked after decompression, as the server does.
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(zr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var batch models.MetricsList
		if err := easyjson.Unmarshal(body, &batch); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		once.Do(func() {
			info := batchInfo{
				method:          r.Method,
				path:            r.URL.Path,
				contentType:     r.Header.Get("Content-Type"),
				contentEncoding: r.Header.Get("Content-Encoding"),
				signatureValid:  signature.Verify(body, []byte(key), r.Header.Get(signature.Header)),
				types:           make(map[string]string, len(batch)),
			}
			for _, m := range batch {
				info.types[m.ID] = m.MType
			}
			first <- info
		})
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	a := agent.NewAgent(
		srv.URL,
		10*time.Millisecond, // poll interval; 2 s by default in cmd/agent
		50*time.Millisecond, // report interval; 10 s by default in cmd/agent
		repository.NewMemStorage(),
		zap.NewNop(),
		agent.WithSignKey([]byte(key)),
		agent.WithRateLimit(2),
	)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.Run(ctx) // returns after ctx is cancelled and the final report is sent
	}()

	info := <-first
	cancel()
	<-done

	fmt.Println(info.method, info.path)
	fmt.Println("Content-Type:", info.contentType)
	fmt.Println("Content-Encoding:", info.contentEncoding)
	fmt.Println("signature valid:", info.signatureValid)
	for _, name := range []string{"Alloc", "HeapAlloc", "RandomValue", "PollCount"} {
		fmt.Printf("%s: %s\n", name, info.types[name])
	}

	// Output:
	// POST /updates/
	// Content-Type: application/json
	// Content-Encoding: gzip
	// signature valid: true
	// Alloc: gauge
	// HeapAlloc: gauge
	// RandomValue: gauge
	// PollCount: counter
}
