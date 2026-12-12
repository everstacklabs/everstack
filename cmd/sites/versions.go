package sites

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
)

type versionView struct {
	Version   int32  `json:"version" yaml:"version"`
	Status    string `json:"status" yaml:"status"`
	Files     int32  `json:"files" yaml:"files"`
	Bytes     int64  `json:"bytes" yaml:"bytes"`
	Published string `json:"published" yaml:"published"`
}

func newVersionsCmd() *cobra.Command {
	return &cobra.Command{Use: "versions <name>", Short: "List retained site builds", Long: "Show finalized builds with their publication time, size and current or pending deletion state.", Example: "  evs sites versions product-docs", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		factory, err := newFactory(cmd)
		if err != nil {
			return err
		}
		items := []versionView{}
		var cursor int32
		for {
			res, err := factory.Sites().ListSiteVersions(cmd.Context(), connect.NewRequest(&pb.ListSiteVersionsRequest{Slug: args[0], BeforeVersion: cursor}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			for _, v := range res.Msg.Versions {
				item := versionView{Version: v.Version, Files: v.FileCount, Bytes: v.TotalBytes, Status: "retained"}
				if v.FinalizedAt != nil {
					item.Published = v.FinalizedAt.AsTime().Format(time.RFC3339)
				}
				if v.Version == res.Msg.CurrentVersion {
					item.Status = "current"
				} else if v.DeletionPending {
					item.Status = "deleting"
				}
				items = append(items, item)
			}
			next := res.Msg.NextBeforeVersion
			if next == 0 {
				break
			}
			if next < 0 || (cursor != 0 && next >= cursor) {
				return errors.New("invalid version cursor")
			}
			cursor = next
		}
		if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"versions": items}); handled || err != nil {
			return err
		}
		printer, err := cmdutil.Printer(cmd)
		if err != nil {
			return err
		}
		rows := make([][]string, 0, len(items))
		for _, v := range items {
			rows = append(rows, []string{fmt.Sprint(v.Version), v.Status, fmt.Sprint(v.Files), fmt.Sprint(v.Bytes), v.Published})
		}
		printer.Table([]string{"VERSION", "STATUS", "FILES", "BYTES", "PUBLISHED"}, rows)
		return nil
	}}
}

func newChangeVersionCmd(remove bool) *cobra.Command {
	cmd := &cobra.Command{Use: "rollback <name> <version>", Short: "Restore a retained build", Long: "Verify the earlier build and switch the site to it. Keeps current settings and supersedes pending uploads.", Example: "  evs sites rollback product-docs 3", Args: cobra.ExactArgs(2)}
	if remove {
		cmd.Use = "delete-version <name> <version>"
		cmd.Short = "Queue a previous site build for deletion"
		cmd.Long = "Remove an inactive version permanently. Storage is released after object cleanup."
		cmd.Example = "  evs sites delete-version product-docs 3"
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		n, err := strconv.ParseInt(args[1], 10, 32)
		if err != nil || n < 1 {
			return errors.New("version must be a positive integer")
		}
		version := int32(n)
		slug := args[0]
		factory, err := newFactory(cmd)
		if err != nil {
			return err
		}
		api := factory.Sites()
		if remove {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Permanently delete version %d of %q?", version, slug)) {
				return errors.New("deletion cancelled")
			}
			if _, err = api.DeleteSiteVersion(cmd.Context(), connect.NewRequest(&pb.DeleteSiteVersionRequest{Slug: slug, Version: version})); err != nil {
				return cmdutil.MapError(err)
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"name": slug, "version": version, "deletion_pending": true}); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Queued version %d of %q for deletion.\n", version, slug)
			return nil
		}
		latest, err := api.GetSite(cmd.Context(), connect.NewRequest(&pb.GetSiteRequest{Slug: slug}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		current := latest.Msg.GetSite().GetCurrentVersion()
		if current == 0 || current == version {
			return errors.New("choose a previous version of a published site")
		}
		if !cmdutil.Confirm(cmd, fmt.Sprintf("Replace version %d of %q with version %d and supersede pending uploads?", current, slug, version)) {
			return errors.New("rollback cancelled")
		}
		res, err := api.RollbackSite(cmd.Context(), connect.NewRequest(&pb.RollbackSiteRequest{Slug: slug, Version: version, ExpectedCurrentVersion: current}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		return printSite(cmd, res.Msg.GetSite())
	}
	return cmd
}
