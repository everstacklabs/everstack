package deviceauth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type Status string

const (
	StatusPending    Status = "pending"
	StatusAuthorized Status = "authorized"
	StatusDenied     Status = "denied"
)

type Session struct {
	ID        uuid.UUID  `db:"id"`
	UserCode  string     `db:"user_code"`
	ClientID  string     `db:"client_id"`
	Scope     string     `db:"scope"`
	Status    Status     `db:"status"`
	UserID    *uuid.UUID `db:"user_id"`
	OrgID     *uuid.UUID `db:"org_id"`
	ExpiresAt time.Time  `db:"expires_at"`
	CreatedAt time.Time  `db:"created_at"`
}

var ErrSessionNotFound = errors.New("device authorization session not found")

type Store interface {
	Create(ctx context.Context, clientID, scope string, ttl time.Duration) (*Session, error)
	GetByDeviceCode(ctx context.Context, deviceCode string) (*Session, error)
	GetByUserCode(ctx context.Context, userCode string) (*Session, error)
	Approve(ctx context.Context, userCode string, userID, orgID uuid.UUID) error
	Deny(ctx context.Context, userCode string) error
	CleanupExpired(ctx context.Context) (int64, error)
}

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, clientID, scope string, ttl time.Duration) (*Session, error) {
	deviceCode, err := randomToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate device code: %w", err)
	}
	userCode, err := generateUserCode()
	if err != nil {
		return nil, fmt.Errorf("generate user code: %w", err)
	}

	session := &Session{
		ID:         uuid.New(),
		DeviceCode: deviceCode,
		UserCode:   userCode,
		ClientID:   clientID,
		Scope:      scope,
		Status:     StatusPending,
		ExpiresAt:  time.Now().UTC().Add(ttl),
	}
	if err != nil {
		return nil, err
	}
	return session, nil
}

func (r *Repository) GetByDeviceCode(ctx context.Context, deviceCode string) (*Session, error) {
	var session Session
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func (r *Repository) GetByUserCode(ctx context.Context, userCode string) (*Session, error) {
	var session Session
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func (r *Repository) Approve(ctx context.Context, userCode string, userID, orgID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE device_authorization_sessions
		SET status = 'authorized', user_id = $1, org_id = $2
		WHERE REPLACE(UPPER(user_code), '-', '') = $3
		  AND status = 'pending'
		  AND expires_at > NOW()
	`, userID, orgID, normalizeUserCode(userCode))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func (r *Repository) Deny(ctx context.Context, userCode string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE device_authorization_sessions
		SET status = 'denied'
		WHERE REPLACE(UPPER(user_code), '-', '') = $1
		  AND status = 'pending'
	`, normalizeUserCode(userCode))
	return err
}

func (r *Repository) CleanupExpired(ctx context.Context) (int64, error) {
	result, err := r.db.ExecContext(ctx, `
		DELETE FROM device_authorization_sessions
		WHERE expires_at < NOW()
	`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func normalizeUserCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

func randomToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func generateUserCode() (string, error) {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	code := make([]byte, 8)
	for i := range code {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			return "", err
		}
		code[i] = chars[n.Int64()]
	}
	return fmt.Sprintf("%s-%s", string(code[:4]), string(code[4:])), nil
}
