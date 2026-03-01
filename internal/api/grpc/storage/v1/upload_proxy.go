package v1

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	storagepkg "github.com/everstacklabs/everstack/internal/storage"
)

const maxUploadSize = 100 << 20 // 100 MB

// UploadProxyHandler returns an http.HandlerFunc that accepts multipart file
// uploads and streams them directly to the configured object store (R2/S3/MinIO),
// bypassing presigned URLs entirely. This avoids browser CORS issues.
//
// POST /api/v1/storage/upload
// Form fields: purpose, reference_type, reference_id (all optional strings)
// File field:  file
//
// Returns JSON: { "objectId": "...", "key": "..." }
func (s *Server) UploadProxyHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
		if err := r.ParseMultipartForm(maxUploadSize); err != nil {
			http.Error(w, "file too large or bad request", http.StatusBadRequest)
			return
		}

		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file field", http.StatusBadRequest)
			return
		}
		defer file.Close()

		tenantID := s.getTenantID(r.Context(), r.FormValue("tenant_id"))
		if tenantID == "" {
			tenantID = contextkeys.GetTenantID(r.Context())
		}
		if tenantID == "" {
			http.Error(w, "tenant_id required", http.StatusBadRequest)
			return
		}

		purpose := r.FormValue("purpose")
		if purpose == "" {
			purpose = "upload"
		}
		referenceType := r.FormValue("reference_type")
		referenceId := r.FormValue("reference_id")

		store, cfg, err := s.getStoreForConfig(r.Context(), "", tenantID)
		if err != nil {
			http.Error(w, fmt.Sprintf("storage not configured: %v", err), http.StatusInternalServerError)
			return
		}

		objectID := uuid.New().String()
		filename := header.Filename
		contentType := header.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		key := fmt.Sprintf("tenants/%s/%s/%s/%s", tenantID, purpose, objectID, filename)

		bucket := ""
		if cfg != nil {
			bucket = cfg.Bucket
		}

		etag, err := store.Put(r.Context(), bucket, key, contentType, file)
		if err != nil {
			http.Error(w, fmt.Sprintf("upload failed: %v", err), http.StatusInternalServerError)
			return
		}

		// Register the object in the DB
		if s.db != nil {
			configID := ""
			if cfg != nil {
				configID = cfg.ID
			}
			_, dbErr := s.db.ExecContext(r.Context(), `
				INSERT INTO object_storage_objects (id, tenant_id, config_id, key, filename, content_type, size_bytes, purpose, reference_id, reference_type, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
			`, objectID, tenantID, configID, key, filename, contentType, header.Size, purpose, referenceId, referenceType)
			if dbErr != nil {
				http.Error(w, fmt.Sprintf("failed to register object: %v", dbErr), http.StatusInternalServerError)
				return
			}

			// Update usage tracking
			quota := storagepkg.NewQuotaEnforcer(s.db)
			_ = quota.IncrementUsage(r.Context(), tenantID, header.Size)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"objectId": objectID,
			"key":      key,
			"etag":     etag,
		})
	}
}
