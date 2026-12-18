package handler_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/handler"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/repository"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/signature"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/usecase"
)

// newExampleServer starts a test server with the same routes and middleware
// as cmd/server, on an in-memory storage. A non-empty key turns on
// WithSignature, as the -k flag does.
func newExampleServer(key string) *httptest.Server {
	log := zap.NewNop()
	store := repository.NewMemStorage()
	update := usecase.NewMetricUpdate(store)
	read := usecase.NewMetricRead(store)
	auditor := audit.NewPublisher(log) // no observers: the audit is off

	r := chi.NewRouter()
	r.Use(handler.WithLogging(log), handler.CompressionHandler(log))
	if key != "" {
		r.Use(handler.WithSignature([]byte(key), log))
	}
	r.Post("/update/", handler.UpdateMetricsJSONHandler(&update, auditor, log))
	r.Post("/updates/", handler.UpdateMetricsBatchJSONHandler(&update, auditor, log))
	r.Post("/value/", handler.GetMetricValueJSONHandler(&read, log))
	r.Post("/update/{type}/{name}/{value}", handler.UpdateMetricsHandler(&update, auditor, log))
	r.Get("/value/{type}/{name}", handler.GetMetricValueHandler(&read))
	r.Get("/", handler.ListMetricsHandler(&read))
	r.Get("/ping", handler.PingHandler(newExampleDB(), time.Second, log))
	return httptest.NewServer(r)
}

// do sends a request and prints the status and the body of the response.
func do(method, url, contentType, body string) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		fmt.Println(err)
		return
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.StatusCode, strings.TrimSpace(string(respBody)))
}

// The legacy URL API: the metric is in the path, the value comes back as
// plain text.
func ExampleUpdateMetricsHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodPost, srv.URL+"/update/gauge/Alloc/1.5", "text/plain", "")
	do(http.MethodPost, srv.URL+"/update/counter/PollCount/3", "text/plain", "")
	do(http.MethodPost, srv.URL+"/update/counter/PollCount/2", "text/plain", "")
	do(http.MethodPost, srv.URL+"/update/counter/PollCount/1.5", "text/plain", "") // not an int64

	// Output:
	// 200 OK
	// 200 OK
	// 200 OK
	// 400 metric "PollCount": invalid counter value: strconv.ParseInt: parsing "1.5": invalid syntax
}

func ExampleGetMetricValueHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodPost, srv.URL+"/update/gauge/Alloc/1.5", "text/plain", "")
	do(http.MethodPost, srv.URL+"/update/counter/PollCount/3", "text/plain", "")

	do(http.MethodGet, srv.URL+"/value/gauge/Alloc", "", "")
	do(http.MethodGet, srv.URL+"/value/counter/PollCount", "", "")
	do(http.MethodGet, srv.URL+"/value/gauge/Unknown", "", "")

	// Output:
	// 200 OK
	// 200 OK
	// 200 1.5
	// 200 3
	// 404 404 page not found
}

// The JSON API: one metric per request. A counter adds delta to the stored
// value.
func ExampleUpdateMetricsJSONHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodPost, srv.URL+"/update/", "application/json", `{"id":"Alloc","type":"gauge","value":1.5}`)
	do(http.MethodPost, srv.URL+"/update/", "application/json", `{"id":"PollCount","type":"counter","delta":3}`)
	do(http.MethodPost, srv.URL+"/update/", "application/json", `{"id":"PollCount","type":"counter"}`) // no delta

	do(http.MethodPost, srv.URL+"/value/", "application/json", `{"id":"PollCount","type":"counter"}`)

	// Output:
	// 200 OK
	// 200 OK
	// 400 metric "PollCount": invalid counter value
	// 200 {"id":"PollCount","type":"counter","delta":3}
}

// A batch is stored all-or-nothing: one invalid metric rejects the whole
// request.
func ExampleUpdateMetricsBatchJSONHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodPost, srv.URL+"/updates/", "application/json", `[
		{"id":"Alloc","type":"gauge","value":1.5},
		{"id":"PollCount","type":"counter","delta":3},
		{"id":"PollCount","type":"counter","delta":2}
	]`)
	do(http.MethodPost, srv.URL+"/updates/", "application/json", `[
		{"id":"Alloc","type":"gauge","value":100},
		{"id":"Bad","type":"histogram","value":1}
	]`)

	do(http.MethodPost, srv.URL+"/value/", "application/json", `{"id":"Alloc","type":"gauge"}`)
	do(http.MethodPost, srv.URL+"/value/", "application/json", `{"id":"PollCount","type":"counter"}`)

	// Output:
	// 200 OK
	// 400 batch item #1: metric "Bad": invalid metric type
	// 200 {"id":"Alloc","type":"gauge","value":1.5}
	// 200 {"id":"PollCount","type":"counter","delta":5}
}

func ExampleGetMetricValueJSONHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodPost, srv.URL+"/update/", "application/json", `{"id":"Alloc","type":"gauge","value":1.5}`)

	do(http.MethodPost, srv.URL+"/value/", "application/json", `{"id":"Alloc","type":"gauge"}`)
	do(http.MethodPost, srv.URL+"/value/", "application/json", `{"id":"Unknown","type":"gauge"}`)
	do(http.MethodPost, srv.URL+"/value/", "application/json", `{"id":"Alloc"}`)

	// Output:
	// 200 OK
	// 200 {"id":"Alloc","type":"gauge","value":1.5}
	// 404 404 page not found
	// 400 metric type is missing
}

// GET / lists all metrics as an HTML page: gauges, then counters, each
// sorted by name.
func ExampleListMetricsHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodPost, srv.URL+"/updates/", "application/json", `[
		{"id":"PollCount","type":"counter","delta":3},
		{"id":"HeapAlloc","type":"gauge","value":2048},
		{"id":"Alloc","type":"gauge","value":1.5}
	]`)

	do(http.MethodGet, srv.URL+"/", "", "")

	// Output:
	// 200 OK
	// 200 <html><body><h1>Metrics</h1><ul><li>gauge Alloc = 1.5</li><li>gauge HeapAlloc = 2048</li><li>counter PollCount = 3</li></ul></body></html>
}

// GET /ping checks the database connection. Here the database is a stub
// that always answers; with a real one it is a *sql.DB opened with the
// pgx driver.
func ExamplePingHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	do(http.MethodGet, srv.URL+"/ping", "", "")

	// Output:
	// 200
}

// The agent sends its batches gzip-compressed and accepts a compressed
// response. Responses shorter than a few bytes, like "OK", are sent as is.
func ExampleCompressionHandler() {
	srv := newExampleServer("")
	defer srv.Close()

	post := func(path, body string) {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(body))
		_ = zw.Close()

		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Content-Encoding", "gzip")
		// Set by hand, so the client does not decompress the response itself.
		req.Header.Set("Accept-Encoding", "gzip")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			fmt.Println(err)
			return
		}
		defer resp.Body.Close()

		var respBody io.Reader = resp.Body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(resp.Body)
			if err != nil {
				fmt.Println(err)
				return
			}
			respBody = zr
		}
		data, _ := io.ReadAll(respBody)
		fmt.Printf("%d Content-Encoding=%q %s\n", resp.StatusCode, resp.Header.Get("Content-Encoding"), data)
	}

	post("/updates/", `[{"id":"Alloc","type":"gauge","value":1.5}]`)
	post("/value/", `{"id":"Alloc","type":"gauge"}`)

	// Output:
	// 200 Content-Encoding="" OK
	// 200 Content-Encoding="gzip" {"id":"Alloc","type":"gauge","value":1.5}
}

// With a key (-k / KEY) a signed request is checked and the response is
// signed with the same key in the HashSHA256 header. A request with a wrong
// signature gets 400 with an empty (and still signed) body and never reaches
// the handler.
func ExampleWithSignature() {
	const key = "secret"
	srv := newExampleServer(key)
	defer srv.Close()

	send := func(body, sig string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/value/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(signature.Header, sig)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			fmt.Println(err)
			return
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		valid := signature.Verify(data, []byte(key), resp.Header.Get(signature.Header))
		fmt.Printf("%d %q (response signature valid: %t)\n", resp.StatusCode, data, valid)
	}

	do(http.MethodPost, srv.URL+"/update/gauge/Alloc/1.5", "text/plain", "")

	body := `{"id":"Alloc","type":"gauge"}`
	send(body, signature.Sum([]byte(body), []byte(key)))
	send(body, signature.Sum([]byte(body), []byte("wrong key")))

	// Output:
	// 200 OK
	// 200 "{\"id\":\"Alloc\",\"type\":\"gauge\",\"value\":1.5}" (response signature valid: true)
	// 400 "" (response signature valid: true)
}

// newExampleDB returns a *sql.DB whose every connection answers Ping: enough
// for PingHandler without a running PostgreSQL.
func newExampleDB() *sql.DB {
	return sql.OpenDB(stubConnector{})
}

type stubConnector struct{}

func (stubConnector) Connect(context.Context) (driver.Conn, error) { return stubConn{}, nil }
func (stubConnector) Driver() driver.Driver                        { return stubDriver{} }

type stubDriver struct{}

func (stubDriver) Open(string) (driver.Conn, error) { return stubConn{}, nil }

// stubConn supports nothing but Ping; PingHandler needs nothing else.
type stubConn struct{}

func (stubConn) Ping(context.Context) error { return nil }
func (stubConn) Prepare(string) (driver.Stmt, error) {
	return nil, driver.ErrSkip
}
func (stubConn) Close() error              { return nil }
func (stubConn) Begin() (driver.Tx, error) { return nil, driver.ErrSkip }
