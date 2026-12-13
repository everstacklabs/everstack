package database

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jmoiron/sqlx"
)

// A prompt created with content must be immediately usable as v1, including
// when the next request is an evaluation. Older two-event streams remain valid.
func (pm *ProjectionManager) handlePromptCreated(ctx context.Context, event Event) error {
	var p struct {
		ID          string              `json:"id"`
		Tenant      string              `json:"tenant_id"`
		Name        string              `json:"name"`
		Description string              `json:"description"`
		Tags        []string            `json:"tags"`
		Created     string              `json:"created_at"`
		Updated     string              `json:"updated_at"`
		Initial     *promptVersionEvent `json:"initial_version"`
	}
	if err := json.Unmarshal(event.Payload, &p); err != nil {
		return err
	}
	if pm.db == nil {
		return nil
	}
	if p.Initial != nil && (p.Initial.Prompt != p.ID || p.Initial.Tenant != p.Tenant || p.Initial.Version != 1) {
		return errors.New("initial version must belong to its prompt")
	}
	tx, err := pm.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO prompts (id,tenant_id,name,description,tags,created_at,updated_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (id) DO NOTHING`, p.ID, p.Tenant, p.Name, p.Description, promptArray(p.Tags), p.Created, p.Updated)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 1 && p.Initial != nil {
		if err := p.Initial.insert(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func promptArray(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	return string(payloadJSON(values))
}

func (pm *ProjectionManager) handlePromptUpdated(ctx context.Context, event Event) error {
	var p struct {
		ID          string    `json:"id"`
		Tenant      string    `json:"tenant_id"`
		Name        *string   `json:"name"`
		Description *string   `json:"description"`
		Tags        *[]string `json:"tags"`
		Updated     string    `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &p); err != nil {
		return err
	}
	if pm.db == nil {
		return nil
	}
	var tags *string
	if p.Tags != nil {
		data := promptArray(*p.Tags)
		tags = &data
	}
	var id string
	return pm.db.GetContext(ctx, &id, `UPDATE prompts SET name=COALESCE($3, name),
        description=COALESCE($4, description),tags=COALESCE($5::jsonb, tags), updated_at=GREATEST($6,updated_at)
        WHERE id=$1 AND tenant_id=$2 AND archived_at IS NULL RETURNING id`, p.ID, p.Tenant, p.Name, p.Description, tags, p.Updated)
}

func (pm *ProjectionManager) handlePromptDeleted(ctx context.Context, event Event) error {
	var p struct {
		ID      string `json:"id"`
		Tenant  string `json:"tenant_id"`
		Deleted string `json:"deleted_at"`
	}
	if err := json.Unmarshal(event.Payload, &p); err != nil {
		return err
	}
	if pm.db == nil {
		return nil
	}
	var id string
	return pm.db.GetContext(ctx, &id, `UPDATE prompts SET archived_at=COALESCE(archived_at,$3)
        WHERE id=$1 AND tenant_id=$2 RETURNING id`, p.ID, p.Tenant, p.Deleted)
}

type promptVersionEvent struct {
	ID       string          `json:"id"`
	Prompt   string          `json:"prompt_id"`
	Tenant   string          `json:"tenant_id"`
	Version  int             `json:"version"`
	Messages json.RawMessage `json:"messages"`
	Config   map[string]any  `json:"config"`
	Labels   []string        `json:"labels"`
	Commit   string          `json:"commit_message"`
	Author   string          `json:"created_by"`
	Created  string          `json:"created_at"`
	Updated  string          `json:"updated_at"`
}

func (p promptVersionEvent) insert(ctx context.Context, tx *sqlx.Tx) error {
	config := "{}"
	if len(p.Config) > 0 {
		config = string(payloadJSON(p.Config))
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO prompt_versions
        (id,prompt_id,tenant_id,version,messages,config,labels,commit_message,created_by,created_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
        ON CONFLICT (id) DO NOTHING`, p.ID, p.Prompt, p.Tenant, p.Version, string(p.Messages), config, promptArray(p.Labels), p.Commit, p.Author, p.Created)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// Replay of the very same version is safe. A foreign ID must never
		// make a newly-created prompt appear to have received its first version.
		var ok bool
		return tx.GetContext(ctx, &ok, `SELECT true FROM prompt_versions WHERE id=$1 AND prompt_id=$2 AND tenant_id=$3 AND version=$4`, p.ID, p.Prompt, p.Tenant, p.Version)
	}
	return p.removeSiblingLabels(ctx, tx)
}

func (p promptVersionEvent) removeSiblingLabels(ctx context.Context, tx *sqlx.Tx) error {
	if len(p.Labels) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE prompt_versions SET labels=labels - ARRAY(SELECT jsonb_array_elements_text($4::jsonb))
       WHERE prompt_id=$1 AND tenant_id=$2 AND version<>$3
       AND labels ?| ARRAY(SELECT jsonb_array_elements_text($4::jsonb))`, p.Prompt, p.Tenant, p.Version, promptArray(p.Labels))
	return err
}

func (pm *ProjectionManager) handlePromptVersionCreated(ctx context.Context, event Event) error {
	return pm.projectPromptVersion(ctx, event, true)
}

func (pm *ProjectionManager) handlePromptVersionLabelsSet(ctx context.Context, event Event) error {
	return pm.projectPromptVersion(ctx, event, false)
}

// Serializing on the parent prevents two publishers from both owning a
// deployment label. A failed insert or missing target rolls back every move.
func (pm *ProjectionManager) projectPromptVersion(ctx context.Context, event Event, create bool) error {
	var p promptVersionEvent
	if err := json.Unmarshal(event.Payload, &p); err != nil {
		return err
	}
	if pm.db == nil {
		return nil
	}
	tx, err := pm.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := p.Updated
	if create {
		at = p.Created
	}
	var id string
	if err := tx.GetContext(ctx, &id, `UPDATE prompts SET updated_at=GREATEST(updated_at,$3::timestamptz)
        WHERE id=$1 AND tenant_id=$2 AND archived_at IS NULL RETURNING id`, p.Prompt, p.Tenant, at); err != nil {
		return err
	}
	if create {
		if err := p.insert(ctx, tx); err != nil {
			return err
		}
	} else {
		if err := tx.GetContext(ctx, &id, `UPDATE prompt_versions SET labels=$4::jsonb
            WHERE prompt_id=$1 AND tenant_id=$2 AND version=$3 RETURNING id`, p.Prompt, p.Tenant, p.Version, promptArray(p.Labels)); err != nil {
			return err
		}
		if err := p.removeSiblingLabels(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}
