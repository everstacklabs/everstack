package v1

// Persistent sandbox volumes (POR-77).
//
// Volumes are named persistent storage units backed by S3-compatible object
// storage (via FUSE mount). Multiple sandboxes can mount the same volume
// simultaneously. Subpath isolation prevents cross-sandbox contamination.
//
// API:
//   POST   /v1/volumes          -- create volume
//   GET    /v1/volumes          -- list volumes
//   DELETE /v1/volumes/{id}     -- delete volume
//
// Volume attachment is specified at sandbox creation time in the existing
// mounts field (type="everstack-volume", bucket=volume_id).

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
)

// Volume is a persistent storage unit.
type Volume struct {
	ID        string    `db:"id"         json:"id"`
	TenantID  string    `db:"tenant_id"  json:"tenant_id"`
	Name      string    `db:"name"       json:"name"`
	SizeBytes int64     `db:"size_bytes" json:"size_bytes"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// volumeRepo handles volume DB operations.
type volumeRepo struct {
	db *sqlx.DB
}

func (r *volumeRepo) create(tenantID, name string) (*Volume, error) {
	id := "vol_" + volRandomHex(10)
	const q = `
		INSERT INTO sandbox_volumes (id, tenant_id, name, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW())
		RETURNING *`
	var v Volume
	if err := r.db.Get(&v, q, id, tenantID, name); err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *volumeRepo) list(tenantID string) ([]Volume, error) {
	const q = `SELECT * FROM sandbox_volumes WHERE tenant_id = $1 ORDER BY updated_at DESC LIMIT 100`
	var vs []Volume
	if err := r.db.Select(&vs, q, tenantID); err != nil {
		return nil, err
	}
	if vs == nil {
		vs = []Volume{}
	}
	return vs, nil
}

func (r *volumeRepo) delete(tenantID, id string) error {
	const q = `DELETE FROM sandbox_volumes WHERE id = $1 AND tenant_id = $2`
	res, err := r.db.Exec(q, id, tenantID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func volRandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// HandleListVolumes serves GET /v1/volumes.
func (s *Server) HandleListVolumes(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "database not configured")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), r.URL.Query().Get("tenant_id"))
	repo := &volumeRepo{db: s.db}
	vols, err := repo.list(tenantID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"volumes": vols, "total": len(vols)})
}

// HandleCreateVolume serves POST /v1/volumes.
// Body: { "name": string, "tenant_id"?: string }
func (s *Server) HandleCreateVolume(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "database not configured")
		return
	}
	var body struct {
		Name     string `json:"name"`
		TenantID string `json:"tenant_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Name == "" {
		writeJSONError(w, http.StatusBadRequest, "name is required")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), body.TenantID)
	repo := &volumeRepo{db: s.db}
	vol, err := repo.create(tenantID, body.Name)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(vol)
}

// HandleDeleteVolume serves DELETE /v1/volumes/{volume_id}.
func (s *Server) HandleDeleteVolume(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "database not configured")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), r.URL.Query().Get("tenant_id"))
	id := mux.Vars(r)["volume_id"]
	repo := &volumeRepo{db: s.db}
	if err := repo.delete(tenantID, id); err != nil {
		if err == sql.ErrNoRows {
			writeJSONError(w, http.StatusNotFound, "volume not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
