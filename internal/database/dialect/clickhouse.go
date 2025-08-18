package dialect

import (
	"context"

	"github.com/jmoiron/sqlx"
)

type ClickHouse struct{}

func (ClickHouse) Name() string { return "clickhouse" }

func (ClickHouse) EnsureSchema(ctx context.Context, db *sqlx.DB) error {
	_, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS events (
    stream String,
    id String,
    type String,
    payload String,
    created_at Int64
) ENGINE = MergeTree() ORDER BY (stream, id, created_at);`)
	return err
}

func (ClickHouse) InsertEventQuery() string {
	return `INSERT INTO events(stream, id, type, payload, created_at) VALUES (?,?,?,?,?)`
}
