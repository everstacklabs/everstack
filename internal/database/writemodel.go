package database

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/database/dialect"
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
	// Ensure schema and dialect-specific insert
	insert := `INSERT INTO everstack.events(stream, id, type, payload, created_at) VALUES ($1,$2,$3,$4,$5)`
	if w.d != nil {
		if err := w.d.EnsureSchema(ctx, w.conn.RW); err != nil {
			return err
		}
		insert = w.d.InsertEventQuery()
	}
	for _, e := range events {
		if _, err := tx.ExecContext(ctx, insert, e.Stream, e.ID, e.Type, e.Payload, e.CreatedAt); err != nil {
			return err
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
