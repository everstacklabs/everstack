package prompts

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	promptsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1"
	"github.com/spf13/cobra"
)

func newUpdateCmd() *cobra.Command {
	var name, description string
	var tags []string
	var clearTags bool
	cmd := &cobra.Command{
		Use:   "update <name|id>",
		Short: "Update prompt metadata",
		Long:  "Update a prompt's name, description, or tags without creating a content version.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("name") && !cmd.Flags().Changed("description") && !cmd.Flags().Changed("tag") && !clearTags {
				return fmt.Errorf("provide at least one of --name, --description, --tag, or --clear-tags")
			}
			if cmd.Flags().Changed("tag") && clearTags {
				return fmt.Errorf("--tag and --clear-tags cannot be used together")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolvePrompt(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			req := &promptsv1.UpdatePromptRequest{Id: item.GetId()}
			if cmd.Flags().Changed("name") {
				req.Name = &name
			}
			if cmd.Flags().Changed("description") {
				req.Description = &description
			}
			if cmd.Flags().Changed("tag") || clearTags {
				req.SetTags = true
				if !clearTags {
					req.Tags = tags
				}
			}
			if _, err := factory.Prompts().UpdatePrompt(cmd.Context(), connect.NewRequest(req)); err != nil {
				return cmdutil.MapError(err)
			}
			out := summarizePrompt(item)
			if req.Name != nil {
				out.Name = req.GetName()
			}
			if req.Description != nil {
				out.Description = req.GetDescription()
			}
			if req.GetSetTags() {
				out.Tags = append([]string(nil), req.GetTags()...)
			}
			return printPrompt(cmd, out)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new prompt name")
	cmd.Flags().StringVar(&description, "description", "", "new prompt description")
	cmd.Flags().StringSliceVar(&tags, "tag", nil, "replacement tag (repeatable)")
	cmd.Flags().BoolVar(&clearTags, "clear-tags", false, "remove all prompt tags")
	return cmd
}
