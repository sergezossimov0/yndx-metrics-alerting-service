// Package handler implements the HTTP API of the metrics server: handlers for
// every endpoint and the middleware that wraps them.
//
// The router itself is built in cmd/server (newRouter) with chi:
//
//	POST /update/{type}/{name}/{value}  UpdateMetricsHandler
//	GET  /value/{type}/{name}           GetMetricValueHandler
//	POST /update/                       UpdateMetricsJSONHandler
//	POST /updates/                      UpdateMetricsBatchJSONHandler
//	POST /value/                        GetMetricValueJSONHandler
//	GET  /                              ListMetricsHandler
//	GET  /ping                          PingHandler
//
// A metric has a type, "gauge" (float64, replaced on update) or "counter"
// (int64, added on update), and a name; see models.Metrics for the JSON form.
//
// Middleware, in the order the server applies it: WithLogging (access log),
// CompressionHandler (gzip of requests and responses) and, when a key is set,
// WithSignature (HashSHA256 signature of bodies).
//
// Handlers depend on small interfaces (MetricUpdater, MetricBatchUpdater,
// MetricReader, AuditPublisher), not on a concrete storage, so they can be
// tested and reused with any implementation. The examples show every endpoint
// on an in-memory storage.
package handler
