package dialect

import (
	"context"

	"github.com/jmoiron/sqlx"
)

type Postgres struct{}

func (Postgres) Name() string { return "postgres" }

func (Postgres) EnsureSchema(ctx context.Context, db *sqlx.DB) error {
	_, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS events (
    stream      TEXT    NOT NULL,
    id          TEXT    NOT NULL,
    type        TEXT    NOT NULL,
    payload     BYTEA   NOT NULL,
    created_at  BIGINT  NOT NULL,
    PRIMARY KEY (stream, id, created_at)
);`)
	return err
}

func (Postgres) InsertEventQuery() string {
	return `INSERT INTO events(stream, id, type, payload, created_at) VALUES ($1,$2,$3,$4,$5)`
}
