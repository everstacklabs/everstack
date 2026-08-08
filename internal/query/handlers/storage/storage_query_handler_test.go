package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/storageauth"
	"github.com/jmoiron/sqlx"
)

func TestStorageQueriesRequireTenant(t *testing.T) {
	tests := []struct {
		name     string
		validate func() error
	}{
		{
			name:     "get storage config",
			validate: func() error { return NewGetStorageConfigQuery("config-1", "").Validate() },
		},
		{
			name:     "list storage configs",
			validate: func() error { return NewListStorageConfigsQuery("").Validate() },
		},
		{
			name:     "list storage objects",
			validate: func() error { return NewListObjectsQuery("", "", "", "", 0, 0).Validate() },
		},
		{
			name:     "get storage usage",
			validate: func() error { return NewGetStorageUsageQuery("").Validate() },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.validate(); err == nil {
				t.Fatal("Validate() error = nil, want missing tenant error")
			}
		})
	}
}

func TestStorageQueryHandlersAuthorizeTenantBeforeDatabaseAccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	xdb := sqlx.NewDb(db, "sqlmock")

	tests := []struct {
		name string
		call func(context.Context) error
	}{
		{
			name: "get config",
			call: func(ctx context.Context) error {
				_, err := NewGetStorageConfigHandler(xdb).Handle(ctx, NewGetStorageConfigQuery("config-1", "tenant-1"))
				return err
			},
		},
		{
			name: "list configs",
			call: func(ctx context.Context) error {
				_, err := NewListStorageConfigsHandler(xdb).Handle(ctx, NewListStorageConfigsQuery("tenant-1"))
				return err
			},
		},
		{
			name: "list objects",
			call: func(ctx context.Context) error {
				_, err := NewListStorageObjectsHandler(xdb).Handle(ctx, NewListObjectsQuery("tenant-1", "", "", "", 0, 0))
				return err
			},
		},
		{
			name: "get usage",
			call: func(ctx context.Context) error {
				_, err := NewGetStorageUsageHandler(xdb).Handle(ctx, NewGetStorageUsageQuery("tenant-1"))
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+" unauthenticated", func(t *testing.T) {
			if err := tt.call(context.Background()); !errors.Is(err, storageauth.ErrUnauthenticated) {
				t.Fatalf("Handle() error = %v, want unauthenticated", err)
			}
		})
		t.Run(tt.name+" cross tenant", func(t *testing.T) {
			ctx := contextkeys.WithAuthenticatedAPIKey(context.Background(), "tenant-2", "verified-key-hash")
			if err := tt.call(ctx); !errors.Is(err, storageauth.ErrPermissionDenied) {
				t.Fatalf("Handle() error = %v, want permission denied", err)
			}
		})
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("authorization should run before SQL: %v", err)
	}
}

var _ query.Query = (*GetStorageConfigQuery)(nil)
