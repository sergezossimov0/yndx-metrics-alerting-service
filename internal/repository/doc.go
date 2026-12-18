// Package repository stores metrics. It has no business logic: the use cases
// in package usecase decide what to store, the storages here only keep it.
//
//   - MemStorage keeps metrics in memory; it is also the agent's buffer of
//     collected metrics.
//   - Snapshot persists a MemStorage to a JSON file and restores it on start:
//     after every update (synchronous mode) or periodically with Run.
//   - PostgresStorage keeps metrics in PostgreSQL; ApplyMigrations creates and
//     updates its schema.
//
// The server picks one of them at start: PostgreSQL when a DSN is set,
// otherwise memory with the file snapshot (see cmd/server).
package repository
