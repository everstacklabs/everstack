package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/database/dialect"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// SQLWriter is a simple sqlx-backed event appender for SQL backends.
type SQLWriter struct {
	conn *Conn
	d    dialect.Dialect
}

func NewSQLWriter(conn *Conn, d dialect.Dialect) *SQLWriter { return &SQLWriter{conn: conn, d: d} }

func (w *SQLWriter) Append(ctx context.Context, events ...Event) error {
	if w.conn == nil || w.conn.RW == nil {
		return fmt.Errorf("sql writer: missing connection")
	}
	tx, err := w.conn.RW.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Choose dialect-specific insert; migrations are handled at startup, not per write
	insert := `INSERT INTO everstack.events(stream, id, type, payload, created_at) VALUES ($1,$2,$3,$4,$5)`
	if w.d != nil {
		insert = w.d.InsertEventQuery()
	}
	for _, e := range events {
		// Defaults
		payloadSize := len(e.Payload)
		sum := sha256.Sum256(e.Payload)
		payloadHash := hex.EncodeToString(sum[:])
		var blobID *string // set for CH if externalized

		// For ClickHouse, optionally externalize large payloads to event_blobs
		switch w.d.(type) {
		case dialect.ClickHouse:
			// Externalize if > 64KB
			const threshold = 64 * 1024
			if payloadSize > threshold {
				id := payloadHash // deterministic id for dedupe potential
				blobID = &id
				// Best-effort insert blob; duplicates are acceptable
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO everstack.event_blobs (blob_id, size_bytes, content) VALUES (?,?,?)",
					id, payloadSize, e.Payload,
				); err != nil {
					logger.WithFields("error", err.Error()).Warn("failed to insert event blob; continuing")
				}
			}
			if _, err := tx.ExecContext(ctx, insert, e.Stream, e.ID, e.Type, e.Payload, e.CreatedAt, payloadSize, payloadHash, blobID); err != nil {
				return err
			}
		default:
			if _, err := tx.ExecContext(ctx, insert, e.Stream, e.ID, e.Type, e.Payload, e.CreatedAt); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// MemoryWriter is a no-op/memory placeholder.
type MemoryWriter struct{ sink *[]Event }

func NewMemoryWriter() *MemoryWriter { b := make([]Event, 0); return &MemoryWriter{sink: &b} }

func (w *MemoryWriter) Append(ctx context.Context, events ...Event) error {
	if w.sink == nil {
		b := make([]Event, 0)
		w.sink = &b
	}
	*w.sink = append(*w.sink, events...)
	_, _ = json.Marshal(events) // placeholder for future logging/metrics
	return nil
}

// FanoutWriter writes to a primary writer and then best-effort to replicas.
// It fails fast if the primary writer fails, but only logs warnings for replica failures.
type FanoutWriter struct {
	primary  Writer
	replicas []Writer
}

func NewFanoutWriter(primary Writer, replicas ...Writer) *FanoutWriter {
	return &FanoutWriter{primary: primary, replicas: replicas}
}

func (w *FanoutWriter) Append(ctx context.Context, events ...Event) error {
	if w.primary == nil {
		return fmt.Errorf("fanout writer: missing primary writer")
	}
	if err := w.primary.Append(ctx, events...); err != nil {
		return err
	}
	for _, r := range w.replicas {
		if r == nil {
			continue
		}
		if err := r.Append(ctx, events...); err != nil {
			logger.WithFields("error", err.Error(), "replica", fmt.Sprintf("%T", r)).Warn("replica append failed; continuing")
		}
	}
	return nil
}
