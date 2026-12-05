package memory

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"
)

func TestIsUniqueViolationRecognisesBothDrivers(t *testing.T) {
	for name, err := range map[string]error{
		"pgx":    fmt.Errorf("exec: %w", &pgconn.PgError{Code: "23505"}),
		"lib/pq": fmt.Errorf("exec: %w", &pq.Error{Code: "23505"}),
	} {
		if !isUniqueViolation(err) {
			t.Errorf("%s unique violation not recognised", name)
		}
	}
	for name, err := range map[string]error{
		"other sqlstate": &pgconn.PgError{Code: "42P01"},
		"plain":          errors.New("duplicate key value violates unique constraint"),
	} {
		if isUniqueViolation(err) {
			t.Errorf("%s wrongly treated as a unique violation", name)
		}
	}
}
