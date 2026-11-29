package storage

import (
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	storagev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/spf13/cobra"
)

type usageView struct {
	TotalBytes          int64  `json:"total_bytes" yaml:"total_bytes"`
	ReservedBytes       int64  `json:"reserved_bytes" yaml:"reserved_bytes"`
	ObjectCount         int64  `json:"object_count" yaml:"object_count"`
	ReservedObjectCount int64  `json:"reserved_object_count" yaml:"reserved_object_count"`
	QuotaBytes          int64  `json:"quota_bytes" yaml:"quota_bytes"`
	UpdatedAt           string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

func newUsageCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "usage",
		Short:   "Show storage usage",
		Long:    "Show used and reserved storage bytes, object counts, and the current quota.",
		Example: "  evs storage usage\n  evs storage usage -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Storage().GetStorageUsage(cmd.Context(), connect.NewRequest(&storagev1.GetStorageUsageRequest{TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			usage := resp.Msg.GetUsage()
			out := usageView{}
			if usage != nil {
				out = usageView{
					TotalBytes:          usage.GetTotalBytes(),
					ReservedBytes:       usage.GetReservedBytes(),
					ObjectCount:         usage.GetObjectCount(),
					ReservedObjectCount: usage.GetReservedObjectCount(),
					QuotaBytes:          usage.GetQuotaBytes(),
				}
				if usage.GetUpdatedAt() != nil && usage.GetUpdatedAt().IsValid() {
					out.UpdatedAt = usage.GetUpdatedAt().AsTime().Format(time.RFC3339)
				}
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			quota := humanBytes(out.QuotaBytes)
			if out.QuotaBytes < 0 {
				quota = "unlimited"
			}
			updated := out.UpdatedAt
			if updated == "" {
				updated = "-"
			}
			printer.Table(
				[]string{"USED", "RESERVED", "OBJECTS", "RESERVED OBJECTS", "QUOTA", "UPDATED"},
				[][]string{{humanBytes(out.TotalBytes), humanBytes(out.ReservedBytes), fmt.Sprint(out.ObjectCount), fmt.Sprint(out.ReservedObjectCount), quota, updated}},
			)
			return nil
		},
	}
}
