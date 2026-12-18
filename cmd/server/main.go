package main

// General API information for swag: swag init -g cmd/server/main.go (see the
// README, section Swagger). It comes after the package clause, so it stays
// out of the godoc of the command.

//	@title Metrics alerting service API
//	@version 1.0
//	@description Collects gauge and counter metrics from agents and serves them back.
//	@description When the server has a key (-k / KEY), request bodies with a HashSHA256 header are
//	@description checked and every response body is signed with HashSHA256.
//	@description Requests and responses may be gzip-compressed (Content-Encoding / Accept-Encoding: gzip).
//	@host localhost:8080
//	@BasePath /

//	@tag.name Update
//	@tag.description Storing metrics
//	@tag.name Read
//	@tag.description Reading metrics
//	@tag.name Info
//	@tag.description Service state

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/config"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/handler"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/logger"
	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/internal/usecase"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	shutdownTimeout     = 5 * time.Second
	dbConnectionTimeout = 2 * time.Second
)

func main() {
	if err := start(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// start wires the server: configuration, logger, storage and router. It is
// separate from main so that deferred cleanups run before os.Exit.
func start() error {
	cfg, err := resolveConfig()
	if err != nil {
		return err
	}

	log, err := logger.New(config.LogLevel())
	if err != nil {
		return err
	}
	defer log.Sync()

	log.Info("server starting", zap.Bool("signing", cfg.key != "")) // never log the key itself

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// before the storage: a bad audit file path fails the start without
	// connecting to the database first
	auditor, closeAudit, err := newAuditPublisher(cfg, log)
	if err != nil {
		return err
	}
	// runs after run has returned, so no handler can publish to a closed file
	defer closeAudit()

	s, err := newStore(ctx, cfg, log)
	if err != nil {
		return err
	}
	// runs after run has returned, i.e. after Shutdown drained in-flight requests
	defer s.close()

	// The servers share one context: SIGTERM stops both, and a failure of
	// either (e.g. the pprof port is taken) stops the other, so a profiling
	// listener that was asked for and did not start is not missed.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return run(gctx, cfg.serverAddress, newRouter(s, []byte(cfg.key), auditor, log), log)
	})
	if cfg.pprofAddress != "" {
		pprofLog := log.With(zap.String("component", "pprof"))
		g.Go(func() error {
			return run(gctx, cfg.pprofAddress, newPprofHandler(), pprofLog)
		})
	}
	return g.Wait()
}

// newRouter wires the handlers. An empty signKey disables the HashSHA256
// check of requests and the signing of responses.
func newRouter(s *storage, signKey []byte, auditor handler.AuditPublisher, log *zap.Logger) http.Handler {
	uc := usecase.NewMetricUpdate(s.update)
	readUC := usecase.NewMetricRead(s.read)
	r := chi.NewRouter()

	httpLog := log.With(zap.String("component", "http"))
	mws := []func(http.Handler) http.Handler{handler.WithLogging(httpLog), handler.CompressionHandler(httpLog)}
	// without a key there is nothing to check or sign, so the middleware is
	// not added at all. It goes after CompressionHandler: the signatures of
	// both the request and the response cover the uncompressed body
	if len(signKey) > 0 {
		mws = append(mws, handler.WithSignature(signKey, httpLog))
	}
	r.Use(mws...)

	r.Post("/update/", handler.UpdateMetricsJSONHandler(&uc, auditor, httpLog))
	r.Post("/updates/", handler.UpdateMetricsBatchJSONHandler(&uc, auditor, httpLog))
	r.Post("/value/", handler.GetMetricValueJSONHandler(&readUC, httpLog))
	r.Post("/update/{type}/{name}/{value}", handler.UpdateMetricsHandler(&uc, auditor, httpLog))
	r.Get("/value/{type}/{name}", handler.GetMetricValueHandler(&readUC))
	r.Get("/", handler.ListMetricsHandler(&readUC))
	r.Get("/ping", handler.PingHandler(s.db, dbConnectionTimeout, httpLog))
	return r
}

// run serves h on addr until ctx is cancelled or the listener fails,
// then shuts the server down gracefully.
func run(ctx context.Context, addr string, h http.Handler, log *zap.Logger) error {
	srv := &http.Server{
		Addr:    addr,
		Handler: h,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("Running server", zap.String("address", addr))
		serverErr <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		log.Info("Shutting down server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-serverErr:
		return err
	}
}
