// Server is the metrics server: it receives metrics from agents over HTTP,
// stores them and serves them back.
//
// Usage:
//
//	server [flags]
//
// The flags are:
//
//	-a ADDRESS             HTTP address to listen on (default localhost:8080)
//	-i STORE_INTERVAL      seconds between file snapshots; 0 writes on every update (default 300)
//	-f FILE_STORAGE_PATH   snapshot file (default metrics-db.json)
//	-r RESTORE             load the snapshot on start (default true)
//	-d DATABASE_DSN        PostgreSQL DSN; when set, metrics are kept in the database
//	-k KEY                 key to check request and sign response bodies (HashSHA256 header)
//	-audit-file AUDIT_FILE file to append audit events to
//	-audit-url AUDIT_URL   URL to POST audit events to
//	-pprof PPROF_ADDRESS   address of a separate pprof listener
//
// Each flag can also be set with the environment variable named after it;
// the variable wins over the flag. The HTTP API is described in package
// internal/handler; the full description is in the README.
package main
