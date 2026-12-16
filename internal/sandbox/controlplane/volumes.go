package controlplane

import (
	"context"
	"errors"
	"fmt"
	"math"
	pathpkg "path"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/everstacklabs/everstack/internal/storage"
)

var (
	ErrVolumesNotConfigured = errors.New("database not configured")
	ErrVolumeSizeInvalid    = errors.New("volume size must be a nonnegative whole number of GiB that fits in bytes")
	ErrVolumeNameRequired   = errors.New("name is required")
	ErrVolumeIDRequired     = errors.New("volume_id is required")
	ErrVolumeNotFound       = errors.New("volume not found")
	ErrVolumeScopeRequired  = errors.New("volume tenant scope is required")
	ErrVolumeMountPath      = errors.New("volume mount_path is invalid")
	ErrVolumeSubPath        = errors.New("volume subpath is invalid")
)

type Volume struct {
	ID              string
	TenantID        string
	Name            string
	SizeBytes       int64
	UsedBytes       int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	UsageMeasuredAt *time.Time
}

type VolumeRepository interface {
	CreateVolume(ctx context.Context, tenantID, name string, sizeBytes int64) (*Volume, error)
	ListVolumes(ctx context.Context, tenantID string) ([]Volume, error)
	DeleteVolume(ctx context.Context, tenantID, id string) error
}

type VolumeService struct {
	LockDelete func(context.Context, string, string) (func(), error)
	repo       VolumeRepository
	store      storage.ObjectStore
}

type CreateVolumeRequest struct {
	Scope  sandbox.TenantInstanceScope
	Name   string
	SizeGB int64
}

func NewVolumeService(repo VolumeRepository, store storage.ObjectStore) *VolumeService {
	return &VolumeService{repo: repo, store: store}
}

func (s *VolumeService) Configured() bool {
	return s != nil && s.repo != nil
}

func (s *VolumeService) ListVolumes(ctx context.Context, scope sandbox.TenantInstanceScope) ([]Volume, error) {
	if !s.Configured() {
		return nil, ErrVolumesNotConfigured
	}
	tenantID, err := volumeTenantID(scope)
	if err != nil {
		return nil, err
	}
	return s.repo.ListVolumes(ctx, tenantID)
}

func (s *VolumeService) CreateVolume(ctx context.Context, req CreateVolumeRequest) (*Volume, error) {
	if !s.Configured() {
		return nil, ErrVolumesNotConfigured
	}
	tenantID, err := volumeTenantID(req.Scope)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, ErrVolumeNameRequired
	}
	if req.SizeGB < 0 || req.SizeGB > math.MaxInt64/(1<<30) {
		return nil, ErrVolumeSizeInvalid
	}
	sizeBytes := req.SizeGB * (1 << 30)
	return s.repo.CreateVolume(ctx, tenantID, name, sizeBytes)
}

func (s *VolumeService) DeleteVolume(ctx context.Context, scope sandbox.TenantInstanceScope, id string) error {
	if !s.Configured() {
		return ErrVolumesNotConfigured
	}
	tenantID, err := volumeTenantID(scope)
	if err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return ErrVolumeIDRequired
	}
	if s.LockDelete != nil {
		// The purge runs before the row delete. Only a single volume ID
		// can name a prefix covered by the production check.
		if len(id) > 255 || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00") {
			return ErrVolumeNotFound
		}
		release, err := s.LockDelete(ctx, scope.SandboxTenantID(), id)
		if err != nil {
			return err
		}
		defer release()
	}
	if err := s.purgeVolumeObjects(ctx, tenantID, id); err != nil {
		return err
	}
	return s.repo.DeleteVolume(ctx, tenantID, id)
}

// A metered repository closes its final usage interval using the same
// listing that is about to be purged. The checkpoint must commit before
// those objects can disappear. A failed purge can then be retried.
type volumeDeleteRecorder interface {
	RecordVolumeBeforeDelete(context.Context, string, string, []storage.BucketObject) error
}

func (s *VolumeService) purgeVolumeObjects(ctx context.Context, tenantID, volumeID string) error {
	if s.store == nil {
		return nil
	}
	bucket := volstore.BucketName(tenantID)
	prefix := VolumeObjectPrefix(volumeID)
	objs, err := s.store.List(ctx, bucket, prefix)
	if err != nil {
		// The backing bucket is provisioned on first mount. An unused
		// volume legitimately has no bucket.
		if storage.IsCode(err, storage.ErrorNotFound) {
			return nil
		}
		return fmt.Errorf("could not list volume objects: %w", err)
	}
	for _, obj := range objs {
		if !strings.HasPrefix(obj.Key, prefix) {
			return errors.New("unexpected object outside volume prefix")
		}
	}
	if recorder, ok := s.repo.(volumeDeleteRecorder); ok {
		if err := recorder.RecordVolumeBeforeDelete(ctx, tenantID, volumeID, objs); err != nil {
			return err
		}
	}
	for _, o := range objs {
		if err := s.store.Delete(ctx, bucket, o.Key); err != nil && !storage.IsCode(err, storage.ErrorNotFound) {
			return fmt.Errorf("could not remove volume objects: %w", err)
		}
	}
	return nil
}

func VolumeObjectPrefix(volumeID string) string {
	return fmt.Sprintf("volumes/%s/", volumeID)
}

func VolumeObjectSubPath(volumeID string) string {
	return "volumes/" + strings.Trim(strings.TrimSpace(volumeID), "/")
}

func NormalizeVolumeMountPath(mountPath string) (string, error) {
	raw := strings.TrimSpace(mountPath)
	if raw == "" {
		return "", fmt.Errorf("%w: path is required", ErrVolumeMountPath)
	}
	if strings.ContainsRune(raw, '\x00') || !strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%w: path must be absolute", ErrVolumeMountPath)
	}
	cleaned := pathpkg.Clean(raw)
	if cleaned == "/" {
		return "", fmt.Errorf("%w: path must not be root", ErrVolumeMountPath)
	}
	if !isAllowedVolumeMountRoot(cleaned) {
		return "", fmt.Errorf("%w: path must be under /mnt or /workspace/mounts", ErrVolumeMountPath)
	}
	return cleaned, nil
}

func NormalizeVolumeSubPath(subPath string) (string, error) {
	original := strings.TrimSpace(subPath)
	if strings.ContainsRune(original, '\x00') || strings.HasPrefix(original, "/") {
		return "", fmt.Errorf("%w: path must be relative", ErrVolumeSubPath)
	}
	raw := strings.Trim(original, "/")
	if raw == "" {
		return "", nil
	}
	cleaned := pathpkg.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", fmt.Errorf("%w: path must not traverse upward", ErrVolumeSubPath)
	}
	return cleaned, nil
}

func isAllowedVolumeMountRoot(cleaned string) bool {
	return cleaned == "/mnt" || strings.HasPrefix(cleaned, "/mnt/") ||
		cleaned == "/workspace/mounts" || strings.HasPrefix(cleaned, "/workspace/mounts/")
}

func volumeTenantID(scope sandbox.TenantInstanceScope) (string, error) {
	scope = scope.Normalize()
	if scope.TenantID != "" {
		return scope.TenantID, nil
	}
	if scope.OrganizationID != "" {
		return scope.OrganizationID, nil
	}
	return "", fmt.Errorf("%w", ErrVolumeScopeRequired)
}
