package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"go.uber.org/zap"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/audit"
)

func TestResolveConfig_PprofDisabledByDefault(t *testing.T) {
	unsetAllServerEnv(t)
	withArgs(t, []string{})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.pprofAddress != "" {
		t.Fatalf("expected pprof disabled, got address %q", got.pprofAddress)
	}
}

func TestResolveConfig_PprofFlag(t *testing.T) {
	unsetAllServerEnv(t)
	withArgs(t, []string{"-pprof=localhost:6060"})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.pprofAddress != "localhost:6060" {
		t.Fatalf("expected pprof address from the flag, got %q", got.pprofAddress)
	}
}

func TestResolveConfig_PprofEnvTakesPrecedenceOverFlag(t *testing.T) {
	unsetAllServerEnv(t)
	t.Setenv("PPROF_ADDRESS", "localhost:7070")
	withArgs(t, []string{"-pprof=localhost:6060"})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.pprofAddress != "localhost:7070" {
		t.Fatalf("expected pprof address from env, got %q", got.pprofAddress)
	}
}

func TestResolveConfig_EmptyPprofEnvKeepsFlag(t *testing.T) {
	unsetAllServerEnv(t)
	t.Setenv("PPROF_ADDRESS", "")
	withArgs(t, []string{"-pprof=localhost:6060"})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.pprofAddress != "localhost:6060" {
		t.Fatalf("expected the flag to stay with empty env, got %q", got.pprofAddress)
	}
}

func TestPprofHandler_ServesProfiles(t *testing.T) {
	h := newPprofHandler()
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/allocs?debug=1", "/debug/pprof/cmdline"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", path, res.Code, res.Body)
		}
	}
}

// The profiles must not leak onto the API router.
func TestNewRouter_DoesNotServePprof(t *testing.T) {
	s := newMemoryStore(memoryConfig(filepath.Join(t.TempDir(), "metrics.json"), 0, false), zap.NewNop())
	t.Cleanup(s.close)
	h := newRouter(s, nil, audit.NewPublisher(zap.NewNop()), zap.NewNop())

	for _, path := range []string{"/debug/pprof/", "/debug/pprof/heap"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404 on the API router, got %d", path, res.Code)
		}
	}
}
