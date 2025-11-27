package logs

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/query"
)

// ListLogsQuery retrieves gateway request logs from ClickHouse OTEL logs
type ListLogsQuery struct {
	query.BaseQuery
	From   time.Time `json:"from,omitempty"`
	To     time.Time `json:"to,omitempty"`
	Offset int       `json:"offset,omitempty"`
}

func NewListLogsQuery(from, to time.Time, userID, traceID string) *ListLogsQuery {
	return &ListLogsQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
			Limit:     100,
		},
		From:   from,
		To:     to,
		Offset: 0,
	}
}

func (q ListLogsQuery) QueryType() string { return "ListLogs" }

func (q ListLogsQuery) Validate() error {
	if !q.From.IsZero() && !q.To.IsZero() && q.From.After(q.To) {
		return fmt.Errorf("from cannot be after to")
	}
	return nil
}
