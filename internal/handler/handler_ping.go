package handler

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"go.uber.org/zap"
)

// PingHandler handles GET /ping: it checks the connection to the database
// with db.PingContext, bounded by timeout.
//
// The response is 200 with an empty body if the database answers, and 500 if
// the ping fails or times out, or if db is nil (the server runs without a
// database). Failures are written to log.
//
// Swagger annotations (swag init, see the README):
//
//	@Tags Info
//	@Summary Check the database connection
//	@ID ping
//	@Success 200 "the database answers"
//	@Failure 500 {string} string "no database, or the ping failed"
//	@Router /ping [get]
func PingHandler(db *sql.DB, timeout time.Duration, log *zap.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if db == nil {
			log.Warn("db is nil")
			http.Error(w, "Database not configured", http.StatusInternalServerError)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		if err := db.PingContext(ctx); err != nil {
			log.Error("Ping failed", zap.Error(err))
			http.Error(w, "Ping failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}
