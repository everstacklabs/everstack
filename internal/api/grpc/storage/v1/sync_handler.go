package v1

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	storagepkg "github.com/everstacklabs/everstack/internal/storage"
)

// SyncHandler returns an http.HandlerFunc that lists objects directly from the
// S3-compatible bucket and upserts any missing objects into the database.
// This allows objects that were placed into the bucket outside of the app
// (e.g. via the AWS CLI) to show up in the UI.
//
// POST /api/v1/storage/sync
// Optional JSON body: { "config_id": "..." }
//
// Returns JSON: { "synced": <count>, "total": <count> }
func (s *Server) SyncHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if s.db == nil {
			http.Error(w, "database not available", http.StatusInternalServerError)
			return
		}

		var body struct {
			TenantID string `json:"tenant_id"`
			ConfigID string `json:"config_id"`
		}
		if r.Body != nil && r.ContentLength > 0 {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}

		tenantID := s.getTenantID(r.Context(), body.TenantID)
		if tenantID == "" {
			tenantID = contextkeys.GetTenantID(r.Context())
		}
		if tenantID == "" {
			http.Error(w, "tenant_id required", http.StatusBadRequest)
			return
		}

		// If a specific config_id is provided, sync only that one.
		// Otherwise, sync ALL configs for this tenant.
		type syncTarget struct {
			configID string
		}

		var targets []syncTarget

		if body.ConfigID != "" {
			targets = append(targets, syncTarget{configID: body.ConfigID})
		} else {
			// Load all config IDs for this tenant
			cfgRows, cfgErr := s.db.QueryContext(r.Context(),
				`SELECT id FROM object_storage_configs WHERE tenant_id = $1 AND enabled = true`,
				tenantID)
			if cfgErr != nil {
				http.Error(w, fmt.Sprintf("failed to list storage configs: %v", cfgErr), http.StatusInternalServerError)
				return
			}
			defer cfgRows.Close()
			for cfgRows.Next() {
				var id string
				if scanErr := cfgRows.Scan(&id); scanErr == nil {
					targets = append(targets, syncTarget{configID: id})
				}
			}
			if len(targets) == 0 {
				http.Error(w, "no storage configs found for tenant", http.StatusNotFound)
				return
			}
		}

		totalSynced := 0
		totalObjects := 0

		for _, t := range targets {
			store, cfg, err := s.getStoreForConfig(r.Context(), t.configID, tenantID)
			if err != nil {
				slog.Error("storage sync: failed to get store for config", "configID", t.configID, "error", err)
				continue
			}

			bucket := ""
			configID := ""
			endpoint := ""
			provider := ""
			pathPrefix := ""
			if cfg != nil {
				bucket = cfg.Bucket
				configID = cfg.ID
				endpoint = cfg.Endpoint
				provider = cfg.Provider
				pathPrefix = cfg.PathPrefix
			}

			slog.Info("storage sync: listing bucket",
				"bucket", bucket,
				"endpoint", endpoint,
				"provider", provider,
				"pathPrefix", pathPrefix,
				"configID", configID,
				"tenantID", tenantID,
			)

			// List all objects from the bucket
			bucketObjects, err := store.List(r.Context(), bucket, "")
			if err != nil {
				slog.Error("storage sync: failed to list bucket objects", "bucket", bucket, "configID", configID, "error", err)
				continue
			}

			// Build a set of keys already tracked in the DB for this config
			existingKeys := make(map[string]bool)
			rows, err := s.db.QueryContext(r.Context(),
				`SELECT key FROM object_storage_objects WHERE tenant_id = $1 AND config_id = $2 AND deleted_at IS NULL`,
				tenantID, configID)
			if err == nil {
				for rows.Next() {
					var k string
					if scanErr := rows.Scan(&k); scanErr == nil {
						existingKeys[k] = true
					}
				}
				rows.Close()
			}

			for _, obj := range bucketObjects {
				if obj.Key == "" || strings.HasSuffix(obj.Key, "/") {
					continue // skip "directory" markers
				}
				if existingKeys[obj.Key] {
					continue // already tracked
				}

				objectID := uuid.New().String()
				filename := filepath.Base(obj.Key)
				contentType := mime.TypeByExtension(filepath.Ext(filename))
				if contentType == "" {
					contentType = "application/octet-stream"
				}

				// Derive purpose from key path if it follows tenants/<id>/<purpose>/... pattern
				purpose := derivePurpose(obj.Key)

				_, dbErr := s.db.ExecContext(r.Context(), `
					INSERT INTO object_storage_objects (id, tenant_id, config_id, key, filename, content_type, size_bytes, purpose, created_at)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
					ON CONFLICT (id) DO NOTHING
				`, objectID, tenantID, configID, obj.Key, filename, contentType, obj.SizeBytes, purpose, obj.LastModified)
				if dbErr != nil {
					continue // skip individual failures
				}

				// Update usage tracking
				quota := storagepkg.NewQuotaEnforcer(s.db)
				_ = quota.IncrementUsage(r.Context(), tenantID, obj.SizeBytes)

				totalSynced++
			}

			totalObjects += len(bucketObjects)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int{
			"synced": totalSynced,
			"total":  totalObjects,
		})
	}
}

// derivePurpose tries to extract the purpose from a key like tenants/<id>/<purpose>/<rest>.
// Falls back to "upload" if the key doesn't match a known purpose.
func derivePurpose(key string) string {
	parts := strings.SplitN(key, "/", 4)
	if len(parts) >= 3 && parts[0] == "tenants" {
		switch parts[2] {
		case "dataset", "artifact", "upload", "eval_result":
			return parts[2]
		}
	}
	return "upload"
}
