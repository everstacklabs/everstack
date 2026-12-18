// Package buckets manages private Hosting files. Only project metadata is
// created in the caller's transaction. Each file operation owns short database
// transactions either side of the managed cell call.
package buckets

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/storage/managed"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"golang.org/x/time/rate"
)

const (
	MaxFileBytes         int64 = 16 << 20
	MaxInstanceBytes     int64 = 1 << 30
	MaxInstanceObjects   int64 = 10000
	DefaultBucketObjects int64 = 5000
	maxUploads                 = 8
	maxDownloads               = 8
	// Per instance and direction, below half of the shared slots, so no two
	// instances together can take every slot from the others.
	maxInstanceTransfers = 3
	requestTimeout       = 60 * time.Second
	blobTimeout          = 45 * time.Second
	leaseDuration        = 2 * time.Minute
)

// The public error boundary intentionally excludes SQL details, filenames,
// provider errors and anything read from a request body.
var (
	ErrInvalid     = errors.New("invalid bucket request")
	ErrTooLarge    = errors.New("file too large")
	ErrChecksum    = errors.New("file checksum mismatch")
	ErrNotFound    = errors.New("resource not found")
	ErrForbidden   = errors.New("bucket operation forbidden")
	ErrConflict    = errors.New("file or request already in use")
	ErrRequestUsed = errors.New("bucket request already used")
	ErrChanged     = errors.New("project changed")
	ErrNotEmpty    = errors.New("bucket contains files")
	ErrPending     = errors.New("bucket has unfinished operations")
	ErrBusy        = errors.New("project is busy")
	ErrQuota       = errors.New("storage limit reached")
	ErrThrottled   = errors.New("too many file requests")
	ErrUnavailable = errors.New("bucket service unavailable")
)

// Scope is server-resolved. Actor is the platform user ID. Membership is the
// current platform membership, including for a gateway-local login. Bucket is
// empty only when creating a new bucket.
type Scope struct {
	Tenant, Project, Environment, Bucket string
	Actor, Membership                    string
}

// Access must intersect the instance allowlist, Hosting and bucket switches,
// canary, origin readiness and projects.Access for the current request.
type Access struct {
	Enabled, Read, Production, Delete bool
	Unavailable                       bool
}

// A Reading is emitted after commit, or after a complete response. An object
// transition has a stable (tenant, bucket, object, direction) identity. No
// reading carries an actor, logical key, credentials or provider metadata.
type Reading struct {
	Tenant, Project, Environment, Bucket, Object string
	BytesDelta, ObjectsDelta, DownloadBytes      int64
	At                                           time.Time
}

type Config struct {
	DB, Accounts *sqlx.DB
	Access       func(context.Context, string) Access
	// Cell is the configured private base cell, before the default-Storage
	// tenant wrapper. Private must be attested by the operator at wiring.
	Cell             managed.Cell
	Private          bool
	MaxBucketObjects int64
	Observe          func(context.Context, Reading)
	// Deleting can veto an already verified permanent removal. The
	// built-in platform decision and gateway fence are always required.
	Deleting func(context.Context, *sqlx.Tx, string) (bool, error)
}

type Store struct {
	db, accounts     *sqlx.DB
	access           func(context.Context, string) Access
	membership       func(context.Context, *sqlx.DB, string, entryaccess.Target) entryaccess.Decision
	blobs            cell
	maxBucketObjects int64
	observe          func(context.Context, Reading)
	admission        func(context.Context, *sqlx.Tx, string, string, admissionCheck) error
	deleting         func(context.Context, *sqlx.Tx, string) (bool, error)
	mu               sync.Mutex
	traffic          map[string]*traffic
	lastSweep        time.Time
}

func New(c Config) (*Store, error) {
	if c.DB == nil || c.Accounts == nil || c.Access == nil || !c.Private {
		return nil, ErrUnavailable
	}
	blobs, err := bindCell(c.Cell)
	if err != nil {
		return nil, err
	}
	if c.MaxBucketObjects == 0 {
		c.MaxBucketObjects = DefaultBucketObjects
	}
	if c.MaxBucketObjects < 1 || c.MaxBucketObjects > MaxInstanceObjects {
		return nil, ErrInvalid
	}
	s := &Store{
		db: c.DB, accounts: c.Accounts, access: c.Access,
		membership: entryaccess.DecideMembership, blobs: blobs, maxBucketObjects: c.MaxBucketObjects,
		observe: c.Observe, traffic: make(map[string]*traffic),
	}
	s.admission = s.verifyAdmission
	s.deleting = s.verifyDeletion
	if c.Deleting != nil {
		s.deleting = func(ctx context.Context, tx *sqlx.Tx, instance string) (bool, error) {
			if ok, err := s.verifyDeletion(ctx, tx, instance); !ok || err != nil {
				return false, err
			}
			return c.Deleting(ctx, tx, instance)
		}
	}
	return s, nil
}

func (s *Store) transaction(ctx context.Context, tenant string, fn func(*sqlx.Tx) error) error {
	err := database.RunWithTenant(ctx, s.db, tenant, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
			return err
		}
		return fn(tx)
	})
	return safeError(err)
}

func safeError(err error) error {
	switch err {
	case nil, ErrInvalid, ErrTooLarge, ErrChecksum, ErrNotFound, ErrForbidden, ErrConflict,
		ErrRequestUsed, ErrChanged, ErrNotEmpty, ErrPending, ErrBusy, ErrQuota, ErrThrottled, ErrUnavailable:
		return err
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return ErrConflict
		case "55P03", "23503":
			return ErrPending
		}
	}
	return ErrUnavailable
}

func exactlyOne(r sql.Result, err error) error {
	if err != nil {
		return safeError(err)
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) emit(scope Scope, id string, r Reading) {
	if s.observe == nil {
		return
	}
	r.Tenant, r.Project, r.Environment, r.Bucket, r.Object = scope.Tenant, scope.Project, scope.Environment, scope.Bucket, id
	// The reading is self-contained. Keep request credentials and identity
	// out of any observer work after the transaction or response.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.observe(ctx, r)
}

// Shared across stores so creating another instance or cell cannot increase
// the number of concurrent uploads on the gateway.
var uploads = make(chan struct{}, maxUploads)

// Downloads hold a shared slot only while reading from the provider. The
// per-instance slot is held until the response is written, so a slow reader
// can delay only its own instance.
var downloads = make(chan struct{}, maxDownloads)

type traffic struct {
	limiter   *rate.Limiter
	active    int
	streaming int
	last      time.Time
}

// admitDownload takes this instance's download slot and then a shared one.
// Call read to release the shared slot once the provider read is done, and
// done (always) when the response is finished.
func (s *Store) admitDownload(tenant string) (read, done func(), err error) {
	if _, err := s.admit(tenant, false); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.traffic[tenant]
	if t.streaming >= maxInstanceTransfers {
		return nil, nil, ErrThrottled
	}
	select {
	case downloads <- struct{}{}:
	default:
		return nil, nil, ErrThrottled
	}
	t.streaming++
	var shared, own sync.Once
	read = func() { shared.Do(func() { <-downloads }) }
	done = func() {
		read()
		own.Do(func() {
			s.mu.Lock()
			t.streaming--
			s.mu.Unlock()
		})
	}
	return read, done, nil
}

// Only called with an authenticated, listed instance. The route also applies
// the normal admission limits before dispatch.
func (s *Store) admit(tenant string, upload bool) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Sub(s.lastSweep) > time.Minute {
		for id, t := range s.traffic {
			if t.active == 0 && t.streaming == 0 && now.Sub(t.last) > time.Minute {
				delete(s.traffic, id)
			}
		}
		s.lastSweep = now
	}
	t := s.traffic[tenant]
	if t == nil {
		t = &traffic{limiter: rate.NewLimiter(20, 60)}
		s.traffic[tenant] = t
	}
	t.last = now
	if !t.limiter.Allow() {
		return nil, ErrThrottled
	}
	if !upload {
		return func() {}, nil
	}
	if t.active >= maxInstanceTransfers {
		return nil, ErrThrottled
	}
	select {
	case uploads <- struct{}{}:
		t.active++
		return func() {
			s.mu.Lock()
			t.active--
			<-uploads
			s.mu.Unlock()
		}, nil
	default:
		return nil, ErrThrottled
	}
}
