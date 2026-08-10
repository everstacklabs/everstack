package v1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/commands"
	storagecmd "github.com/everstacklabs/everstack/internal/commands/handlers/storage"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	storagequery "github.com/everstacklabs/everstack/internal/query/handlers/storage"
	storagepkg "github.com/everstacklabs/everstack/internal/storage"
	storagecredentials "github.com/everstacklabs/everstack/internal/storage/credentials"
	s3store "github.com/everstacklabs/everstack/internal/storage/s3"
	"github.com/everstacklabs/everstack/internal/storageauth"
	storagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const presignExpiry = 15 * time.Minute

func (s *Server) getSys(ctx context.Context) (*cqrs.System, error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}
	return sys, nil
}

func getStorageConfigReadModel(ctx context.Context, sys *cqrs.System, configID, tenantID string) (*storagequery.StorageConfigReadModel, error) {
	res, err := sys.QueryBus.Execute(ctx, storagequery.NewGetStorageConfigQuery(configID, tenantID))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to get storage config"))
	}

	var data interface{} = res
	if response, ok := res.(*query.Response); ok {
		data = response.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("storage config not found"))
	}
	config, ok := data.(*storagequery.StorageConfigReadModel)
	if !ok || config == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid storage config response"))
	}
	return config, nil
}

func (s *Server) requireStorageCredentialCutover(ctx context.Context) error {
	if s.credentialStore == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("storage credential backend is not configured"))
	}
	enabled, err := storagecredentials.CredentialCutoverEnabled(ctx, s.credentialStore)
	if err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("storage credential cutover state is unavailable"))
	}
	if !enabled {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("storage credential cutover is not enabled"))
	}
	return nil
}

func (s *Server) resolveStorageConfigCredentials(ctx context.Context, tenantID string, config *storagequery.StorageConfigReadModel) (storagecredentials.ProviderCredentials, error) {
	if s.credentialStore == nil {
		return storagecredentials.ProviderCredentials{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("storage credential backend is not configured"))
	}
	credentials, reference, err := storagecredentials.ResolveConfigCredentials(ctx, s.credentialStore, tenantID, config.ID, config.CredentialRef)
	if err != nil {
		return storagecredentials.ProviderCredentials{}, connect.NewError(connect.CodeInternal, errors.New("failed to resolve storage credentials"))
	}
	config.CredentialRef = reference
	return credentials, nil
}

func (s *Server) getStoreForConfig(ctx context.Context, configID, tenantID string) (storagepkg.ObjectStore, *storagequery.StorageConfigReadModel, error) {
	if _, err := s.authorizeStorageTenant(ctx, storageauth.ActionConnectionRead, tenantID); err != nil {
		return nil, nil, err
	}
	if s.store != nil && configID == "" {
		// Use pre-configured store (cloud mode)
		return s.store, nil, nil
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Look up the config from DB
	var q query.Query
	if configID != "" {
		q = storagequery.NewGetStorageConfigQuery(configID, tenantID)
	} else {
		// Get default config
		q = storagequery.NewListStorageConfigsQuery(tenantID)
	}

	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInternal, errors.New("failed to get storage config"))
	}

	var cfg *storagequery.StorageConfigReadModel
	if configID != "" {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if data == nil {
			return nil, nil, connect.NewError(connect.CodeNotFound, errors.New("storage config not found"))
		}
		cfg = data.(*storagequery.StorageConfigReadModel)
	} else {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		configs, ok := data.([]storagequery.StorageConfigReadModel)
		if !ok || len(configs) == 0 {
			return nil, nil, connect.NewError(connect.CodeNotFound, errors.New("no storage config found; configure storage first"))
		}
		// Find default config
		for i := range configs {
			if configs[i].IsDefault {
				cfg = &configs[i]
				break
			}
		}
		if cfg == nil {
			cfg = &configs[0]
		}
	}

	credentials, err := s.resolveStorageConfigCredentials(ctx, tenantID, cfg)
	if err != nil {
		return nil, nil, err
	}

	store, err := s3store.New(ctx, s3store.Config{
		Endpoint:          cfg.Endpoint,
		Region:            storageRegionForProvider(cfg.Provider, cfg.Region),
		Bucket:            cfg.Bucket,
		AccessKeyID:       credentials.AccessKeyID,
		SecretAccessKey:   credentials.SecretAccessKey,
		PathPrefix:        cfg.PathPrefix,
		ForcePathStyle:    shouldUsePathStyle(cfg.Provider),
		DisableNativeCopy: shouldDisableNativeCopy(cfg.Provider),
		WireChecksum:      storageWireChecksumForProvider(cfg.Provider),
	})
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInternal, errors.New("failed to create storage client"))
	}

	return store, cfg, nil
}

func shouldUsePathStyle(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "minio", "r2":
		return true
	default:
		return false
	}
}

func shouldDisableNativeCopy(provider string) bool {
	// MinIO does not consistently enforce destination If-None-Match, while R2
	// uses a provider-specific beta header for destination copy conditions.
	// Blob Plane V2 uses the portable direct-read plus conditional-create
	// fallback so copy remains no-overwrite safe on both providers.
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "minio", "r2":
		return true
	default:
		return false
	}
}

func storageWireChecksumForProvider(provider string) s3store.WireChecksumMode {
	if strings.EqualFold(strings.TrimSpace(provider), "r2") {
		return s3store.WireChecksumContentMD5
	}
	return s3store.WireChecksumSHA256
}

func storageRegionForProvider(provider, region string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	r := strings.TrimSpace(region)

	// Cloudflare R2 expects "auto" signing region for S3-compatible APIs.
	if p == "r2" {
		if r != "" && !strings.EqualFold(r, "auto") {
			slog.Warn("storage: overriding non-auto region for R2 provider", "configuredRegion", r)
		}
		return "auto"
	}

	return r
}

func (s *Server) ConfigureStorage(ctx context.Context, req *connect.Request[storagepb.ConfigureStorageRequest]) (*connect.Response[storagepb.ConfigureStorageResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionConnectionConfigure)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	userID := contextkeys.GetUserID(ctx)
	credentials := storagecredentials.ProviderCredentials{
		AccessKeyID: req.Msg.GetAccessKeyId(), SecretAccessKey: req.Msg.GetSecretAccessKey(),
	}
	if err := credentials.Validate(); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if s.credentialStore == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("storage credential backend is not configured"))
	}
	if err := s.requireStorageCredentialCutover(ctx); err != nil {
		return nil, err
	}
	connection := storagepkg.ConnectionConfig{
		Provider: providerToString(req.Msg.GetProvider()), Endpoint: req.Msg.GetEndpoint(),
		Region: storageRegionForProvider(providerToString(req.Msg.GetProvider()), req.Msg.GetRegion()),
		Bucket: req.Msg.GetBucket(), PathPrefix: req.Msg.GetPathPrefix(),
		ForcePathStyle: shouldUsePathStyle(providerToString(req.Msg.GetProvider())),
	}
	if err := s.connectionVerifier.Verify(ctx, connection, credentials); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("storage connection verification failed"))
	}
	credentialRef, err := s.credentialStore.Put(ctx, tenantID, credentials)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to store storage credentials"))
	}

	cmd := storagecmd.NewConfigureStorageCommand(
		tenantID,
		providerToString(req.Msg.GetProvider()),
		req.Msg.GetEndpoint(),
		req.Msg.GetRegion(),
		req.Msg.GetBucket(),
		credentialRef,
		req.Msg.GetPathPrefix(),
		req.Msg.GetIsDefault(),
		userID,
		"",
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		if !commands.EventWasPersisted(err) {
			_ = s.credentialStore.Revoke(ctx, tenantID, credentialRef)
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to configure storage connection"))
	}

	return connect.NewResponse(&storagepb.ConfigureStorageResponse{
		Config: &storagepb.StorageConfig{
			Id:         cmd.ID,
			TenantId:   tenantID,
			Provider:   req.Msg.GetProvider(),
			Endpoint:   req.Msg.GetEndpoint(),
			Region:     req.Msg.GetRegion(),
			Bucket:     req.Msg.GetBucket(),
			PathPrefix: req.Msg.GetPathPrefix(),
			IsDefault:  req.Msg.GetIsDefault(),
			Enabled:    true,
			CreatedAt:  timestamppb.Now(),
			UpdatedAt:  timestamppb.Now(),
		},
	}), nil
}

func (s *Server) GetStorageConfig(ctx context.Context, req *connect.Request[storagepb.GetStorageConfigRequest]) (*connect.Response[storagepb.GetStorageConfigResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionConnectionRead)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	q := storagequery.NewGetStorageConfigQuery(req.Msg.GetConfigId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("storage config not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm := data.(*storagequery.StorageConfigReadModel)
	return connect.NewResponse(&storagepb.GetStorageConfigResponse{
		Config: configReadModelToProto(rm),
	}), nil
}

func (s *Server) ListStorageConfigs(ctx context.Context, req *connect.Request[storagepb.ListStorageConfigsRequest]) (*connect.Response[storagepb.ListStorageConfigsResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionConnectionRead)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	q := storagequery.NewListStorageConfigsQuery(tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var configs []*storagepb.StorageConfig
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]storagequery.StorageConfigReadModel); ok {
			for i := range list {
				configs = append(configs, configReadModelToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&storagepb.ListStorageConfigsResponse{Configs: configs}), nil
}

func (s *Server) UpdateStorageConfig(ctx context.Context, req *connect.Request[storagepb.UpdateStorageConfigRequest]) (*connect.Response[storagepb.UpdateStorageConfigResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionConnectionUpdate)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}
	current, err := getStorageConfigReadModel(ctx, sys, req.Msg.GetConfigId(), tenantID)
	if err != nil {
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)

	cmd := storagecmd.NewUpdateStorageConfigCommand(req.Msg.GetConfigId(), tenantID, userID, "")
	if req.Msg.Endpoint != nil {
		cmd.Endpoint = req.Msg.Endpoint
	}
	if req.Msg.Region != nil {
		cmd.Region = req.Msg.Region
	}
	if req.Msg.Bucket != nil {
		cmd.Bucket = req.Msg.Bucket
	}

	connection := storagepkg.ConnectionConfig{
		Provider:       current.Provider,
		Endpoint:       current.Endpoint,
		Region:         storageRegionForProvider(current.Provider, current.Region),
		Bucket:         current.Bucket,
		PathPrefix:     current.PathPrefix,
		ForcePathStyle: shouldUsePathStyle(current.Provider),
	}
	if req.Msg.Endpoint != nil {
		connection.Endpoint = *req.Msg.Endpoint
	}
	if req.Msg.Region != nil {
		connection.Region = storageRegionForProvider(current.Provider, *req.Msg.Region)
	}
	if req.Msg.Bucket != nil {
		connection.Bucket = *req.Msg.Bucket
	}
	if req.Msg.PathPrefix != nil {
		connection.PathPrefix = *req.Msg.PathPrefix
	}

	connectionChanged := req.Msg.Endpoint != nil || req.Msg.Region != nil || req.Msg.Bucket != nil || req.Msg.PathPrefix != nil
	var newCredentialRef string
	if req.Msg.AccessKeyId != nil || req.Msg.SecretAccessKey != nil {
		if req.Msg.AccessKeyId == nil || req.Msg.SecretAccessKey == nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("both access key id and secret access key are required"))
		}
		credentials := storagecredentials.ProviderCredentials{AccessKeyID: *req.Msg.AccessKeyId, SecretAccessKey: *req.Msg.SecretAccessKey}
		if err := credentials.Validate(); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		if err := s.requireStorageCredentialCutover(ctx); err != nil {
			return nil, err
		}
		if err := s.connectionVerifier.Verify(ctx, connection, credentials); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("storage connection verification failed"))
		}
		newCredentialRef, err = s.credentialStore.Put(ctx, tenantID, credentials)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("failed to store storage credentials"))
		}
		cmd.CredentialRef = &newCredentialRef
		cmd.PreviousCredentialRef = current.CredentialRef
	} else if connectionChanged {
		credentials, err := s.resolveStorageConfigCredentials(ctx, tenantID, current)
		if err != nil {
			return nil, err
		}
		if err := s.connectionVerifier.Verify(ctx, connection, credentials); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("storage connection verification failed"))
		}
	}
	if req.Msg.PathPrefix != nil {
		cmd.PathPrefix = req.Msg.PathPrefix
	}
	if req.Msg.Enabled != nil {
		cmd.Enabled = req.Msg.Enabled
	}

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		if newCredentialRef != "" && !commands.EventWasPersisted(err) {
			_ = s.credentialStore.Revoke(ctx, tenantID, newCredentialRef)
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to update storage connection"))
	}

	updated := *current
	updated.Endpoint = connection.Endpoint
	updated.Region = connection.Region
	updated.Bucket = connection.Bucket
	updated.PathPrefix = connection.PathPrefix
	if req.Msg.Enabled != nil {
		updated.Enabled = *req.Msg.Enabled
	}

	return connect.NewResponse(&storagepb.UpdateStorageConfigResponse{
		Config: configReadModelToProto(&updated),
	}), nil
}

func (s *Server) DeleteStorageConfig(ctx context.Context, req *connect.Request[storagepb.DeleteStorageConfigRequest]) (*connect.Response[storagepb.DeleteStorageConfigResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionConnectionDelete)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}
	current, err := getStorageConfigReadModel(ctx, sys, req.Msg.GetConfigId(), tenantID)
	if err != nil {
		return nil, err
	}

	userID := contextkeys.GetUserID(ctx)

	cmd := storagecmd.NewDeleteStorageConfigCommand(req.Msg.GetConfigId(), tenantID, userID, "")
	cmd.CredentialRef = current.CredentialRef
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to delete storage connection"))
	}

	return connect.NewResponse(&storagepb.DeleteStorageConfigResponse{}), nil
}

func (s *Server) GetPresignedUploadURL(ctx context.Context, req *connect.Request[storagepb.GetPresignedUploadURLRequest]) (*connect.Response[storagepb.GetPresignedUploadURLResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionUploadInitiate)
	if err != nil {
		return nil, err
	}

	store, cfg, err := s.getStoreForConfig(ctx, req.Msg.GetConfigId(), tenantID)
	if err != nil {
		return nil, err
	}

	// Generate object key
	objectID := uuid.New().String()
	purpose := purposeToString(req.Msg.GetPurpose())
	key := fmt.Sprintf("tenants/%s/%s/%s/%s", tenantID, purpose, objectID, req.Msg.GetFilename())

	bucket := ""
	if cfg != nil {
		bucket = cfg.Bucket
	}

	url, headers, err := store.PutPresignedURL(ctx, bucket, key, req.Msg.GetContentType(), req.Msg.GetSizeBytes(), presignExpiry)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to generate upload URL"))
	}

	// Pre-register the object in pending state
	if s.db != nil {
		configID := ""
		if cfg != nil {
			configID = cfg.ID
		}
		_, dbErr := s.db.ExecContext(ctx, `
			INSERT INTO object_storage_objects (id, tenant_id, config_id, key, filename, content_type, size_bytes, purpose, reference_id, reference_type, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
		`, objectID, tenantID, configID, key, req.Msg.GetFilename(), req.Msg.GetContentType(), req.Msg.GetSizeBytes(), purpose, req.Msg.GetReferenceId(), req.Msg.GetReferenceType())
		if dbErr != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to register object: %w", dbErr))
		}
	}

	return connect.NewResponse(&storagepb.GetPresignedUploadURLResponse{
		UploadUrl:        url,
		ObjectId:         objectID,
		Key:              key,
		Headers:          headers,
		ExpiresInSeconds: int64(presignExpiry.Seconds()),
	}), nil
}

func (s *Server) CompleteUpload(ctx context.Context, req *connect.Request[storagepb.CompleteUploadRequest]) (*connect.Response[storagepb.CompleteUploadResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionUploadComplete)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	userID := contextkeys.GetUserID(ctx)

	var metadata map[string]interface{}
	if req.Msg.GetMetadata() != nil {
		metadata = req.Msg.GetMetadata().AsMap()
	}

	cmd := storagecmd.NewCompleteUploadCommand(
		tenantID, req.Msg.GetObjectId(), req.Msg.GetChecksumSha256(),
		req.Msg.GetSizeBytes(), metadata, userID, "",
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Update usage tracking
	if s.db != nil {
		quota := storagepkg.NewQuotaEnforcer(s.db)
		_ = quota.IncrementUsage(ctx, tenantID, req.Msg.GetSizeBytes())
	}

	return connect.NewResponse(&storagepb.CompleteUploadResponse{
		Object: &storagepb.StorageObject{
			Id:       req.Msg.GetObjectId(),
			TenantId: tenantID,
		},
	}), nil
}

func (s *Server) GetPresignedDownloadURL(ctx context.Context, req *connect.Request[storagepb.GetPresignedDownloadURLRequest]) (*connect.Response[storagepb.GetPresignedDownloadURLResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionObjectDownload)
	if err != nil {
		return nil, err
	}

	// Look up the object to get its key and config
	if s.db == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("database not available"))
	}

	var obj struct {
		Key      string `db:"key"`
		ConfigID string `db:"config_id"`
	}
	err = s.db.GetContext(ctx, &obj,
		`SELECT key, config_id FROM object_storage_objects WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
		req.Msg.GetObjectId(), tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("object not found"))
	}

	store, cfg, err := s.getStoreForConfig(ctx, obj.ConfigID, tenantID)
	if err != nil {
		return nil, err
	}

	bucket := ""
	if cfg != nil {
		bucket = cfg.Bucket
	}

	url, err := store.GetPresignedURL(ctx, bucket, obj.Key, presignExpiry)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to generate download URL"))
	}

	return connect.NewResponse(&storagepb.GetPresignedDownloadURLResponse{
		DownloadUrl:      url,
		ExpiresInSeconds: int64(presignExpiry.Seconds()),
	}), nil
}

func (s *Server) DeleteObject(ctx context.Context, req *connect.Request[storagepb.DeleteObjectRequest]) (*connect.Response[storagepb.DeleteObjectResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionObjectDelete)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	userID := contextkeys.GetUserID(ctx)

	// Look up object for key and size
	if s.db != nil {
		var obj struct {
			Key       string `db:"key"`
			ConfigID  string `db:"config_id"`
			SizeBytes int64  `db:"size_bytes"`
		}
		err := s.db.GetContext(ctx, &obj,
			`SELECT key, config_id, size_bytes FROM object_storage_objects WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
			req.Msg.GetObjectId(), tenantID)
		if err == nil {
			// Delete from S3
			store, cfg, storeErr := s.getStoreForConfig(ctx, obj.ConfigID, tenantID)
			if storeErr == nil {
				bucket := ""
				if cfg != nil {
					bucket = cfg.Bucket
				}
				_ = store.Delete(ctx, bucket, obj.Key)
			}

			// Decrement usage
			quota := storagepkg.NewQuotaEnforcer(s.db)
			_ = quota.DecrementUsage(ctx, tenantID, obj.SizeBytes)
		}
	}

	cmd := storagecmd.NewDeleteObjectCommand(tenantID, req.Msg.GetObjectId(), userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&storagepb.DeleteObjectResponse{}), nil
}

func (s *Server) ListObjects(ctx context.Context, req *connect.Request[storagepb.ListObjectsRequest]) (*connect.Response[storagepb.ListObjectsResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionObjectList)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	q := storagequery.NewListObjectsQuery(
		tenantID,
		purposeToString(req.Msg.GetPurpose()),
		req.Msg.GetReferenceId(),
		req.Msg.GetReferenceType(),
		int(req.Msg.GetPageSize()),
		0,
	)

	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var objects []*storagepb.StorageObject
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]storagequery.StorageObjectReadModel); ok {
			for i := range list {
				objects = append(objects, objectReadModelToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&storagepb.ListObjectsResponse{
		Objects:    objects,
		TotalCount: int32(len(objects)),
	}), nil
}

func (s *Server) GetStorageUsage(ctx context.Context, req *connect.Request[storagepb.GetStorageUsageRequest]) (*connect.Response[storagepb.GetStorageUsageResponse], error) {
	tenantID, err := s.authorizeStorage(ctx, storageauth.ActionUsageRead)
	if err != nil {
		return nil, err
	}

	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}

	q := storagequery.NewGetStorageUsageQuery(tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm := data.(*storagequery.StorageUsageReadModel)
	return connect.NewResponse(&storagepb.GetStorageUsageResponse{
		Usage: &storagepb.StorageUsage{
			TenantId:    rm.TenantID,
			TotalBytes:  rm.TotalBytes,
			ObjectCount: rm.ObjectCount,
			UpdatedAt:   timestamppb.New(rm.UpdatedAt),
		},
	}), nil
}

// --- Helpers ---

func providerToString(p storagepb.StorageProvider) string {
	switch p {
	case storagepb.StorageProvider_STORAGE_PROVIDER_S3:
		return "s3"
	case storagepb.StorageProvider_STORAGE_PROVIDER_R2:
		return "r2"
	case storagepb.StorageProvider_STORAGE_PROVIDER_MINIO:
		return "minio"
	case storagepb.StorageProvider_STORAGE_PROVIDER_GCS:
		return "gcs"
	default:
		return "s3"
	}
}

func stringToProvider(s string) storagepb.StorageProvider {
	switch s {
	case "s3":
		return storagepb.StorageProvider_STORAGE_PROVIDER_S3
	case "r2":
		return storagepb.StorageProvider_STORAGE_PROVIDER_R2
	case "minio":
		return storagepb.StorageProvider_STORAGE_PROVIDER_MINIO
	case "gcs":
		return storagepb.StorageProvider_STORAGE_PROVIDER_GCS
	default:
		return storagepb.StorageProvider_STORAGE_PROVIDER_UNSPECIFIED
	}
}

func purposeToString(p storagepb.ObjectPurpose) string {
	switch p {
	case storagepb.ObjectPurpose_OBJECT_PURPOSE_DATASET:
		return "dataset"
	case storagepb.ObjectPurpose_OBJECT_PURPOSE_ARTIFACT:
		return "artifact"
	case storagepb.ObjectPurpose_OBJECT_PURPOSE_UPLOAD:
		return "upload"
	case storagepb.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT:
		return "eval_result"
	case storagepb.ObjectPurpose_OBJECT_PURPOSE_VOICE_AUDIO:
		return "voice_audio"
	default:
		return "upload"
	}
}

func stringToPurpose(s string) storagepb.ObjectPurpose {
	switch s {
	case "dataset":
		return storagepb.ObjectPurpose_OBJECT_PURPOSE_DATASET
	case "artifact":
		return storagepb.ObjectPurpose_OBJECT_PURPOSE_ARTIFACT
	case "upload":
		return storagepb.ObjectPurpose_OBJECT_PURPOSE_UPLOAD
	case "eval_result":
		return storagepb.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT
	case "voice_audio":
		return storagepb.ObjectPurpose_OBJECT_PURPOSE_VOICE_AUDIO
	default:
		return storagepb.ObjectPurpose_OBJECT_PURPOSE_UNSPECIFIED
	}
}

func configReadModelToProto(rm *storagequery.StorageConfigReadModel) *storagepb.StorageConfig {
	return &storagepb.StorageConfig{
		Id:         rm.ID,
		TenantId:   rm.TenantID,
		Provider:   stringToProvider(rm.Provider),
		Endpoint:   rm.Endpoint,
		Region:     rm.Region,
		Bucket:     rm.Bucket,
		PathPrefix: rm.PathPrefix,
		IsDefault:  rm.IsDefault,
		Enabled:    rm.Enabled,
		CreatedAt:  timestamppb.New(rm.CreatedAt),
		UpdatedAt:  timestamppb.New(rm.UpdatedAt),
	}
}

func objectReadModelToProto(rm *storagequery.StorageObjectReadModel) *storagepb.StorageObject {
	obj := &storagepb.StorageObject{
		Id:             rm.ID,
		TenantId:       rm.TenantID,
		ConfigId:       rm.ConfigID,
		Key:            rm.Key,
		Filename:       rm.Filename,
		ContentType:    rm.ContentType,
		SizeBytes:      rm.SizeBytes,
		ChecksumSha256: rm.ChecksumSHA256,
		Purpose:        stringToPurpose(rm.Purpose),
		ReferenceId:    rm.ReferenceID,
		ReferenceType:  rm.ReferenceType,
		CreatedAt:      timestamppb.New(rm.CreatedAt),
	}
	if rm.DeletedAt.Valid {
		obj.DeletedAt = timestamppb.New(rm.DeletedAt.Time)
	}
	return obj
}
