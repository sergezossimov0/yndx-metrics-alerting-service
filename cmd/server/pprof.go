package main

import (
	"net/http"
	"net/http/pprof"
)

// newPprofHandler serves the runtime profiles under /debug/pprof/ (heap,
// allocs, goroutine, profile, trace, ...). It runs on a listener of its own,
// enabled with -pprof / PPROF_ADDRESS, never on the main router: clients of
// the API must not see it, and the profiles must not go through the logging,
// gzip and signature middleware.
//
// The handlers are registered on a new mux rather than imported as
// _ "net/http/pprof": that import registers them on http.DefaultServeMux,
// which would expose them on any server started with a nil handler.
//
// The listener shares shutdownTimeout with the main server: a CPU profile
// still being taken (/debug/pprof/profile?seconds=30) when SIGTERM arrives
// makes the shutdown time out and the server exit with an error.
func newPprofHandler() http.Handler {
	mux := http.NewServeMux()
	// Index also serves the named profiles: /debug/pprof/heap, /allocs, ...
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}
