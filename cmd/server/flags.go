package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/config"
)

type serverConfig struct {
	serverAddress   string
	storeInterval   config.Interval // default 300 seconds, 0 means synchronous writes, negative is invalid
	fileStoragePath string
	restore         bool
	dbConnection    string
	key             string // empty disables signing
	auditFile       string // empty disables the file audit sink
	auditURL        string // empty disables the HTTP audit sink
	pprofAddress    string // empty disables the pprof listener
}

// ---- resolveConfig reads configuration from command line arguments and environment variables.
// Priority is resolved in one place, in order: built-in values, then flags, then env on top.

func resolveConfig() (*serverConfig, error) {
	cfg := &serverConfig{
		storeInterval: config.Interval{
			Duration:  300 * time.Second,
			AllowZero: true,
		},
	}

	fs := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [options]\n", os.Args[0])
		fmt.Fprintln(os.Stderr, "Server startup options:")
		fs.PrintDefaults()
	}

	fs.StringVar(&cfg.serverAddress, "a", "localhost:8080", "HTTP server address")
	fs.Var(&cfg.storeInterval, "i", "store interval in seconds (0 makes writes synchronous)")
	fs.StringVar(&cfg.fileStoragePath, "f", "metrics-db.json", "file storage path")
	fs.BoolVar(&cfg.restore, "r", true, "restore previously saved metrics on startup")
	fs.StringVar(&cfg.dbConnection, "d", "", "database connection string (DSN)")
	fs.StringVar(&cfg.key, "k", "", "key for checking request and signing response bodies (HashSHA256 header)")

	fs.StringVar(&cfg.auditFile, "audit-file", "", "file to append audit events to (empty disables)")
	fs.StringVar(&cfg.auditURL, "audit-url", "", "URL to POST audit events to (empty disables)")
	fs.StringVar(&cfg.pprofAddress, "pprof", "", "address of the pprof listener, e.g. localhost:6060 (empty disables)")

	if err := fs.Parse(config.NormalizeHelpArg(os.Args[1:])); err != nil {
		return nil, err
	}

	if err := applyEnv(cfg); err != nil {
		return nil, err
	}

	if err := validateAuditURL(cfg.auditURL); err != nil {
		return nil, err
	}
	return cfg, nil
}

// validateAuditURL accepts an empty value (the HTTP audit sink is disabled)
// or an absolute http(s) URL with a host. A bad URL fails the startup instead
// of every audit POST failing at runtime.
func validateAuditURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid audit URL %q: want an absolute http(s) URL", raw)
	}
	return nil
}

// applyEnv overrides flag values with environment variables.
// Declared but empty string variables are treated as unset and keep the flag value;
// empty STORE_INTERVAL and RESTORE are parse errors.
func applyEnv(cfg *serverConfig) error {
	if v, ok := os.LookupEnv("ADDRESS"); ok && v != "" {
		cfg.serverAddress = v
	}

	if v, ok := os.LookupEnv("STORE_INTERVAL"); ok {
		if err := cfg.storeInterval.Set(v); err != nil {
			return fmt.Errorf("failed to set STORE_INTERVAL: %w", err)
		}
	}

	if v, ok := os.LookupEnv("FILE_STORAGE_PATH"); ok && v != "" {
		cfg.fileStoragePath = v
	}

	if v, ok := os.LookupEnv("RESTORE"); ok {
		restore, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("failed to set RESTORE: %w", err)
		}
		cfg.restore = restore
	}

	if v, ok := os.LookupEnv("DATABASE_DSN"); ok && v != "" {
		cfg.dbConnection = v
	}

	if v, ok := os.LookupEnv("KEY"); ok && v != "" {
		cfg.key = v
	}

	if v, ok := os.LookupEnv("AUDIT_FILE"); ok && v != "" {
		cfg.auditFile = v
	}

	if v, ok := os.LookupEnv("AUDIT_URL"); ok && v != "" {
		cfg.auditURL = v
	}

	if v, ok := os.LookupEnv("PPROF_ADDRESS"); ok && v != "" {
		cfg.pprofAddress = v
	}

	return nil
}
