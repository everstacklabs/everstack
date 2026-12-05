package everstack

import "context"

// FixAttemptVerdictName is the canonical name for fix attempt verdict scores.
const FixAttemptVerdictName = "fix_attempt_verdict"

// FixAttemptVerdict is a canonical fix attempt outcome.
type FixAttemptVerdict string

const (
	VerdictWin      FixAttemptVerdict = "win"
	VerdictFail     FixAttemptVerdict = "fail"
	VerdictDraw     FixAttemptVerdict = "draw"
	VerdictNoChange FixAttemptVerdict = "no_change"
)

// TraceScore is a score attached to a trace or observation.
type TraceScore struct {
	ID            string   `json:"id"`
	TraceID       string   `json:"trace_id"`
	ObservationID string   `json:"observation_id,omitempty"`
	Name          string   `json:"name"`
	Source        string   `json:"source"`
	DataType      string   `json:"data_type"`
	NumericValue  *float64 `json:"numeric_value,omitempty"`
	StringValue   *string  `json:"string_value,omitempty"`
	BooleanValue  *bool    `json:"boolean_value,omitempty"`
	Comment       string   `json:"comment,omitempty"`
	Timestamp     string   `json:"timestamp,omitempty"`
	CreatedAt     string   `json:"created_at,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

// TraceScoreCreate configures a trace score.
type TraceScoreCreate struct {
	TraceID       string   `json:"traceId"`
	Name          string   `json:"name"`
	Source        string   `json:"source"`
	DataType      string   `json:"dataType"`
	NumericValue  *float64 `json:"numericValue,omitempty"`
	StringValue   *string  `json:"stringValue,omitempty"`
	BooleanValue  *bool    `json:"booleanValue,omitempty"`
	Comment       string   `json:"comment,omitempty"`
	ObservationID string   `json:"observationId,omitempty"`
}

// TraceVerdictOptions configures an optional verdict source and context.
type TraceVerdictOptions struct {
	Source        string
	ObservationID string
	Comment       string
}

// TraceScoresResource manages trace scores.
type TraceScoresResource struct {
	t *Transport
}

// List returns all scores on a trace.
func (r *TraceScoresResource) List(ctx context.Context, traceID string) ([]TraceScore, error) {
	var response struct {
		Scores []TraceScore `json:"scores"`
	}
	err := r.t.Request(ctx, "POST", "/v1/traces/scores/list", map[string]string{"traceId": traceID}, nil, &response)
	return response.Scores, err
}

// Create adds a score to a trace.
func (r *TraceScoresResource) Create(ctx context.Context, score TraceScoreCreate) (*TraceScore, error) {
	if score.Source == "" {
		score.Source = "API"
	}
	var response struct {
		Score TraceScore `json:"score"`
	}
	err := r.t.Request(ctx, "POST", "/v1/traces/scores", score, nil, &response)
	return &response.Score, err
}

// Verdict adds a canonical fix attempt verdict to a trace.
func (r *TraceScoresResource) Verdict(ctx context.Context, traceID string, verdict FixAttemptVerdict, opts *TraceVerdictOptions) (*TraceScore, error) {
	source := "API"
	var observationID, comment string
	if opts != nil {
		if opts.Source != "" {
			source = opts.Source
		}
		observationID = opts.ObservationID
		comment = opts.Comment
	}
	value := string(verdict)
	return r.Create(ctx, TraceScoreCreate{
		TraceID:       traceID,
		Name:          FixAttemptVerdictName,
		Source:        source,
		DataType:      "CATEGORICAL",
		StringValue:   &value,
		ObservationID: observationID,
		Comment:       comment,
	})
}

// Delete removes a score from a trace.
func (r *TraceScoresResource) Delete(ctx context.Context, traceID, scoreID string) error {
	body := map[string]string{"scoreId": scoreID, "traceId": traceID}
	return r.t.Request(ctx, "POST", "/v1/traces/scores/delete", body, nil, nil)
}
