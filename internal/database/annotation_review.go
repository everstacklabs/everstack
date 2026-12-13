package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/evaluations"
)

var (
	ErrReviewAccess        = errors.New("annotation item access denied")
	ErrReviewConflict      = errors.New("the review changed, refresh the item before saving")
	ErrUnknownReviewScorer = errors.New("review scorer not found")
	ErrInvalidReview       = errors.New("invalid review")
)

type ReviewGrade struct {
	ID            string    `json:"id" db:"id"`
	QueueItemID   string    `json:"queue_item_id" db:"queue_item_id"`
	TenantID      string    `json:"tenant_id" db:"tenant_id"`
	ScoreConfigID string    `json:"score_config_id" db:"score_config_id"`
	ScoreID       string    `json:"score_id" db:"score_id"`
	Value         any       `json:"value,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	ScorerName    string    `json:"scorer_name,omitempty" db:"scorer_name"`
	OutputType    string    `json:"output_type,omitempty" db:"output_type"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

type AnnotationReview struct {
	ItemID           string        `json:"item_id"`
	TenantID         string        `json:"tenant_id"`
	UserID           string        `json:"user_id"`
	Status           string        `json:"status"`
	CompletedBy      string        `json:"completed_by,omitempty"`
	SkippedBy        string        `json:"skipped_by,omitempty"`
	CompletedAt      time.Time     `json:"completed_at"`
	UpdatedAt        time.Time     `json:"updated_at"`
	CorrelationID    string        `json:"correlation_id"`
	Scores           []ReviewGrade `json:"scores,omitempty"`
	Revision         int32         `json:"review_revision,omitempty"`
	ExpectedRevision *int32        `json:"-"`
}

// The command and its projection use one atomic writer. The revision is
// allocated while holding the item lock. An older event can never overwrite
// a correction, even when the two arrive within the same microsecond.
func ApplyAnnotationReview(ctx context.Context, db *sqlx.DB, review *AnnotationReview, replay bool) error {
	if db == nil {
		return nil
	}
	actor := review.CompletedBy
	if review.Status == "skipped" {
		actor = review.SkippedBy
	}
	if !replay && (actor == "" || actor != review.UserID) {
		return ErrReviewAccess
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin review: %w", err)
	}
	defer tx.Rollback()
	var current int32
	var required pq.StringArray
	var status string
	err = tx.QueryRowxContext(ctx, `
 SELECT i.review_revision, q.score_config_ids, i.status
 FROM annotation_queue_items i JOIN annotation_queues q ON q.id=i.queue_id AND q.tenant_id=i.tenant_id
 WHERE i.id=$1 AND i.tenant_id=$2 AND (i.assigned_to=$3 OR i.assigned_to='')
   AND (COALESCE(cardinality(q.annotators),0)=0 OR ($3<>'' AND $3=ANY(q.annotators)))
   AND (q.status='active' OR $4)
 FOR UPDATE OF i FOR SHARE OF q`, review.ItemID, review.TenantID, review.UserID, replay).Scan(&current, &required, &status)
	if errors.Is(err, sql.ErrNoRows) {
		if replay {
			return nil
		}
		return ErrReviewAccess
	}
	if err != nil {
		return fmt.Errorf("lock review: %w", err)
	}
	if replay {
		// Events written before review revisions existed have revision zero.
		if current > 0 && review.Revision <= current {
			return nil
		}
	} else {
		if review.ExpectedRevision != nil && current != *review.ExpectedRevision {
			return ErrReviewConflict
		}
		if review.Status == "skipped" && status == "completed" {
			return ErrReviewConflict
		}
		review.Revision = current + 1
	}
	if _, err = tx.ExecContext(ctx, `
  UPDATE annotation_queue_items SET status=$3, completed_by=$4, completed_at=$5, updated_at=$5,
    assigned_at=COALESCE(assigned_at,$5), assigned_to=$6, review_revision=$7
  WHERE id=$1 AND tenant_id=$2`, review.ItemID, review.TenantID, review.Status, actor, review.CompletedAt, review.UserID, review.Revision); err != nil {
		return fmt.Errorf("update review item: %w", err)
	}
	if err = writeReviewGrades(ctx, tx, review, required, replay); err != nil {
		return err
	}
	return tx.Commit()
}

type gradeDefinition struct {
	ID         string `db:"id"`
	Name       string `db:"name"`
	OutputType string `db:"output_type"`
	DataType   string `db:"data_type"`
	evaluations.ScorerSpec
	Choices    []byte `db:"choice_scores"`
	Min, Max   *float64
	Categories []byte
}

func (d gradeDefinition) accepts(value any) bool {
	switch v := value.(type) {
	case bool:
		return d.OutputType == "boolean"
	case float64:
		return d.OutputType == "numeric" && !math.IsNaN(v) && !math.IsInf(v, 0) && (d.Min == nil || v >= *d.Min) && (d.Max == nil || v <= *d.Max)
	case string:
		if (d.OutputType != "categorical" && d.OutputType != "choice") || strings.TrimSpace(v) == "" || len(v) > 4096 {
			return false
		}
		var options map[string]string
		if len(d.Categories) > 0 && json.Unmarshal(d.Categories, &options) != nil {
			return false
		}
		var choices []struct {
			Choice string `json:"choice"`
		}
		if len(d.Choices) > 0 && json.Unmarshal(d.Choices, &choices) != nil {
			return false
		}
		for _, choice := range choices {
			if choice.Choice == v {
				return true
			}
		}
		for _, label := range options {
			if label == v {
				return true
			}
		}
		// Older categorical rubrics allow free text. A multiple-choice
		// judge must have an explicitly configured match.
		return len(options) == 0 && len(choices) == 0 && d.OutputType == "categorical"
	}
	return false
}

func writeReviewGrades(ctx context.Context, tx *sqlx.Tx, review *AnnotationReview, required []string, replay bool) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM annotation_item_scores WHERE queue_item_id = $1 AND tenant_id = $2`, review.ItemID, review.TenantID); err != nil {
		return fmt.Errorf("clear previous review: %w", err)
	}
	if review.Status == "skipped" {
		return nil
	}
	ids := append([]string{}, required...)
	seen := make(map[string]bool)
	for _, grade := range review.Scores {
		if seen[grade.ScoreConfigID] || len(grade.Reason) > 8000 || len(grade.ScoreID) > 255 {
			return fmt.Errorf("%w: duplicate grade or oversized reference or note", ErrInvalidReview)
		}
		seen[grade.ScoreConfigID] = true
		if len(required) == 0 || replay {
			ids = append(ids, grade.ScoreConfigID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var defs []gradeDefinition
	if err := tx.SelectContext(ctx, &defs, `
 SELECT id,name,data_type,output_type,min_value AS min,max_value AS max,categories,choice_scores,
        scorer_type, COALESCE(scorer_language,'') AS scorer_language, COALESCE(scorer_code,'')<>'' AS has_code,
        COALESCE(eval_prompt,'')<>'' OR COALESCE(messages,'[]'::jsonb) NOT IN ('[]'::jsonb,'null'::jsonb) AS has_judge,
        COALESCE(dag_definition::text,'') NOT IN ('','{}','null','[]') AS has_dag
 FROM score_configs WHERE tenant_id=$1 AND id=ANY($2::text[]) AND (NOT is_archived OR $3)
 FOR SHARE`, review.TenantID, pq.StringArray(ids), replay); err != nil {
		return fmt.Errorf("load review rubric: %w", err)
	}
	byID := make(map[string]gradeDefinition, len(defs))
	for _, d := range defs {
		d.OutputType = evaluations.OutputType(d.DataType, d.OutputType, evaluations.HasDefinition(d.Choices), d.Kind(d.DataType) == "manual")
		byID[d.ID] = d
	}
	for i := range review.Scores {
		grade := &review.Scores[i]
		d, ok := byID[grade.ScoreConfigID]
		if !ok {
			if replay {
				continue
			}
			return ErrUnknownReviewScorer
		}
		if !replay || grade.ScorerName == "" {
			grade.ScorerName = d.Name
			grade.OutputType = d.OutputType
		}
		var value any
		if grade.Value != nil {
			if !replay && !d.accepts(grade.Value) {
				return fmt.Errorf("%w: check the %s value for %s", ErrInvalidReview, d.OutputType, d.Name)
			}
			raw, err := json.Marshal(grade.Value)
			if err != nil {
				return ErrInvalidReview
			}
			value = string(raw)
		} else if !replay && grade.ScoreID == "" {
			return fmt.Errorf("%w: enter a grade for %s", ErrInvalidReview, d.Name)
		}
		if _, err := tx.ExecContext(ctx, `
   INSERT INTO annotation_item_scores(id,queue_item_id,score_config_id,score_id,tenant_id,created_at,value,reason,scorer_name,output_type)
   VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10)`, grade.ID, review.ItemID, grade.ScoreConfigID, grade.ScoreID, review.TenantID, grade.CreatedAt, value, grade.Reason, grade.ScorerName, grade.OutputType); err != nil {
			return fmt.Errorf("write review grade: %w", err)
		}
	}
	// Older clients submitted opaque score references. Keep accepting these.
	// A typed review must cover every currently available criterion.
	if !replay && review.ExpectedRevision != nil {
		for _, d := range defs {
			if !seen[d.ID] {
				return fmt.Errorf("%w: enter a grade for %s", ErrInvalidReview, d.Name)
			}
		}
	}
	return nil
}

func (pm *ProjectionManager) handleAnnotationItemCompleted(ctx context.Context, event Event) error {
	return pm.replayReview(ctx, event, "completed")
}
func (pm *ProjectionManager) handleAnnotationItemSkipped(ctx context.Context, event Event) error {
	return pm.replayReview(ctx, event, "skipped")
}
func (pm *ProjectionManager) replayReview(ctx context.Context, event Event, status string) error {
	var review AnnotationReview
	if err := json.Unmarshal(event.Payload, &review); err != nil {
		return fmt.Errorf("decode review event: %w", err)
	}
	review.Status = status
	return ApplyAnnotationReview(ctx, pm.db, &review, true)
}
