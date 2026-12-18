// Package receipts records the result IDs of a Hosting operation in the
// caller's transaction. A receipt is never proof of access to a resource.
package receipts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

var (
	ErrConflict    = errors.New("request_conflict")
	ErrInvalid     = errors.New("invalid hosting receipt")
	ErrUnavailable = errors.New("hosting receipt unavailable")
)

// Store uses the same gateway database as the operation and its managed
// credential keyring. Retain previous keys until their last receipts expire.
type Store struct {
	DB     *sqlx.DB
	Cipher *encryption.CredentialCipher
}

type Key struct{ Tenant, RequestID string }

// Claim is constructed by the server after authorization. Input is the typed,
// validated intent, including expected revisions, bindings and secret edits.
// Exclude generated result IDs. TTL defaults to 7 days (30 for app starts).
type Claim struct {
	Operation, Actor, Membership    string
	Project, Environment, Component string
	Input                           any
	TTL                             time.Duration
}

func (k Key) valid() bool {
	id, err := uuid.Parse(k.RequestID)
	return validID(k.Tenant) && len(k.RequestID) == 36 && err == nil && id != uuid.Nil
}

// Peek checks a committed result before remote preparation. On a miss, call
// LockTx and CheckTx even if no preparation was needed.
func (s *Store) Peek(ctx context.Context, k Key, c Claim) (json.RawMessage, bool, error) {
	if s.DB == nil {
		return nil, false, ErrUnavailable
	}
	return s.lookup(ctx, s.DB, k, c)
}

// LockTx is StepReceipt. Take it before admission, grouping or row locks.
// A waiting retry needs a new snapshot in CheckTx after its predecessor ends.
func (s *Store) LockTx(ctx context.Context, tx *sqlx.Tx, k Key) error {
	if tx == nil || !k.valid() {
		return ErrInvalid
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return err
	}
	var isolation string
	if err := tx.GetContext(ctx, &isolation, `SELECT current_setting('transaction_isolation')
 FROM pg_advisory_xact_lock(hashtextextended('hosting-receipt/'||$1||'/'||$2::uuid::text,0))`,
		k.Tenant, k.RequestID); err != nil {
		return err
	}
	if isolation != "read committed" {
		return ErrInvalid
	}
	return nil
}

// CheckTx runs in a separate statement after LockTx. Supply the current
// authorized identity and re-resolve returned IDs in scope before use.
func (s *Store) CheckTx(ctx context.Context, tx *sqlx.Tx, k Key, c Claim) (json.RawMessage, bool, error) {
	if tx == nil {
		return nil, false, ErrInvalid
	}
	return s.lookup(ctx, tx, k, c)
}

func (s *Store) lookup(ctx context.Context, db sqlx.QueryerContext, k Key, c Claim) (json.RawMessage, bool, error) {
	input, err := s.input(k, c)
	if err != nil {
		return nil, false, err
	}
	var same bool
	var version int
	var sealed string
	var mac, raw []byte
	err = db.QueryRowxContext(ctx, `SELECT actor_id=$3 AND membership_id=$4 AND operation=$5
 AND COALESCE(project_id,'')=$6 AND COALESCE(environment_id,'')=$7 AND COALESCE(component_id,'')=$8,
 mac_version,sealed_mac_key,input_mac,result FROM hosting_operation_receipts
 WHERE tenant_id=$1 AND request_id=$2 AND expires_at>statement_timestamp()`,
		k.Tenant, k.RequestID, c.Actor, c.Membership, c.Operation, c.Project, c.Environment, c.Component).
		Scan(&same, &version, &sealed, &mac, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !same {
		return nil, false, ErrConflict
	}
	result, err := resultIDs(raw)
	if err != nil || version != macVersion {
		return nil, false, ErrUnavailable
	}
	if err := s.verify(k, c, input, result, mac, sealed); err != nil {
		return nil, false, err
	}
	return result, true, nil
}

// RecordTx follows a locked miss and the domain writes. Pass only a flat
// object of server-issued IDs. Roll back the whole transaction on any error.
func (s *Store) RecordTx(ctx context.Context, tx *sqlx.Tx, k Key, c Claim, result any) error {
	if tx == nil {
		return ErrInvalid
	}
	input, err := s.input(k, c)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return ErrInvalid
	}
	ids, err := resultIDs(raw)
	if err != nil {
		return err
	}
	mac, sealed, err := s.seal(k, c, input, ids)
	if err != nil {
		return err
	}
	// Expired IDs can be reused even if the sweeper hasn't run yet. A live
	// collision must abort the transaction, never overwrite a prior result.
	if _, err := tx.ExecContext(ctx, `DELETE FROM hosting_operation_receipts
 WHERE tenant_id=$1 AND request_id=$2 AND expires_at<=statement_timestamp()`, k.Tenant, k.RequestID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hosting_operation_receipts
 (tenant_id,request_id,actor_id,membership_id,operation,project_id,environment_id,component_id,
 mac_version,sealed_mac_key,input_mac,result,expires_at)
 VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),NULLIF($8,''),$9,$10,$11,$12,
 statement_timestamp()+$13::bigint * interval '1 microsecond')`,
		k.Tenant, k.RequestID, c.Actor, c.Membership, c.Operation, c.Project, c.Environment, c.Component,
		macVersion, sealed, mac, ids, c.lifetime().Microseconds())
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrConflict
	}
	return err
}

// Sweep is a maintenance operation across instances. Bound each batch and
// never reclaim a live receipt even if the caller's clock is fast.
func (s *Store) Sweep(ctx context.Context, now time.Time, limit int) (int, error) {
	if s.DB == nil {
		return 0, ErrUnavailable
	}
	if limit <= 0 {
		return 0, nil
	}
	res, err := s.DB.ExecContext(ctx, `WITH expired AS (
 SELECT tenant_id,request_id FROM hosting_operation_receipts
 WHERE expires_at<=LEAST($1::timestamptz,statement_timestamp())
 ORDER BY expires_at,tenant_id,request_id LIMIT $2 FOR UPDATE SKIP LOCKED
) DELETE FROM hosting_operation_receipts r USING expired e
 WHERE r.tenant_id=e.tenant_id AND r.request_id=e.request_id`, now, min(limit, 1000))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
