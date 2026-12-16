// Package prompts implements prompt library commands for the Everstack CLI.
package prompts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	promptsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gopkg.in/yaml.v3"
)

const promptPageSize = int32(100)

type promptSummary struct {
	ID            string           `json:"id" yaml:"id"`
	Name          string           `json:"name" yaml:"name"`
	Description   string           `json:"description,omitempty" yaml:"description,omitempty"`
	Tags          []string         `json:"tags,omitempty" yaml:"tags,omitempty"`
	LatestVersion int32            `json:"latest_version" yaml:"latest_version"`
	VersionCount  int32            `json:"version_count" yaml:"version_count"`
	Labels        map[string]int32 `json:"labels,omitempty" yaml:"labels,omitempty"`
	CreatedAt     string           `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt     string           `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
	ArchivedAt    string           `json:"archived_at,omitempty" yaml:"archived_at,omitempty"`
}

type versionSummary struct {
	ID            string   `json:"id" yaml:"id"`
	Version       int32    `json:"version" yaml:"version"`
	Labels        []string `json:"labels,omitempty" yaml:"labels,omitempty"`
	CommitMessage string   `json:"commit_message,omitempty" yaml:"commit_message,omitempty"`
	CreatedBy     string   `json:"created_by,omitempty" yaml:"created_by,omitempty"`
	CreatedAt     string   `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	MessageCount  int      `json:"message_count" yaml:"message_count"`
}

// New creates the `evs prompts` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prompts",
		Short: "Manage versioned prompts in Everstack",
		Long:  "Prompts are named, versioned chat templates stored in the Everstack prompt library.",
		Example: "  " + strings.TrimSpace(`
  evs prompts list
  evs prompts push support-reply -f prompt.txt
  evs prompts versions support-reply`),
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newPushCmd(), newUpdateCmd(), newVersionsCmd(), newDeleteCmd())
	quiet(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List prompts",
		Long:  "List the versioned prompt templates in the Everstack prompt library.",
		Example: "  " + strings.TrimSpace(`
  evs prompts list
  evs prompts list -o json
  evs prompts list -o yaml`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			items := make([]*promptsv1.Prompt, 0)
			err = cmdutil.Paginate(promptPageSize, func(limit, offset int32) ([]*promptsv1.Prompt, error) {
				resp, callErr := factory.Prompts().ListPrompts(cmd.Context(), connect.NewRequest(&promptsv1.ListPromptsRequest{Limit: &limit, Offset: &offset}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetPrompts(), nil
			}, func(item *promptsv1.Prompt) bool {
				items = append(items, item)
				return true
			})
			if err != nil {
				return err
			}
			if cmdutil.OutputFlagSet(cmd) {
				objects, convertErr := promptObjects(items)
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"prompts": objects}); handled || printErr != nil {
					return printErr
				}
			} else if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"prompts": promptSummaries(items)}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No prompts yet. Push one with `evs prompts push <name> -f <file>`.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range promptSummaries(items) {
				rows = append(rows, []string{item.ID, item.Name, strings.Join(item.Tags, ", "), strconv.Itoa(int(item.LatestVersion)), strconv.Itoa(int(item.VersionCount)), item.UpdatedAt})
			}
			printer.Table([]string{"ID", "NAME", "TAGS", "LATEST", "VERSIONS", "UPDATED"}, rows)
			return nil
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <name|id>",
		Short: "Get a prompt",
		Long:  "Get one Everstack prompt by name or ID.",
		Example: "  " + strings.TrimSpace(`
  evs prompts get support-reply
  evs prompts get prompt_123
  evs prompts get support-reply -o yaml`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolvePrompt(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if cmdutil.OutputFlagSet(cmd) {
				object, convertErr := promptObject(item)
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, object); handled || printErr != nil {
					return printErr
				}
			}
			return printPrompt(cmd, summarizePrompt(item))
		},
	}
}

func newPushCmd() *cobra.Command {
	var file, role, description, commitMessage, configJSON string
	var tags, labels []string
	cmd := &cobra.Command{
		Use:   "push <name>",
		Short: "Push prompt text as a new version",
		Long:  "Create a named Everstack prompt or append an immutable version using text from a file or stdin.",
		Example: "  " + strings.TrimSpace(`
  evs prompts push support-reply -f prompt.txt --role system
  evs prompts push support-reply -f prompt.txt --label production --commit-message "Clarify tone"
  cat prompt.txt | evs prompts push support-reply -f -`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if role != "system" && role != "user" && role != "assistant" {
				return fmt.Errorf("--role must be system, user, or assistant")
			}
			messages, err := readMessages(cmd, file, role)
			if err != nil {
				return err
			}
			config, err := parseConfig(configJSON)
			if err != nil {
				return err
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			existing, err := findPromptByName(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if existing == nil {
				resp, callErr := factory.Prompts().CreatePrompt(cmd.Context(), connect.NewRequest(&promptsv1.CreatePromptRequest{Name: args[0], Description: description, Tags: tags, Messages: messages, Config: config, CommitMessage: commitMessage}))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				created := resp.Msg.GetPrompt()
				if len(labels) > 0 {
					if created == nil || created.GetId() == "" || created.GetLatestVersion() < 1 {
						return fmt.Errorf("server created the prompt but did not return the version needed to apply labels")
					}
					if _, labelErr := factory.Prompts().SetPromptLabels(cmd.Context(), connect.NewRequest(&promptsv1.SetPromptLabelsRequest{PromptId: created.GetId(), Version: created.GetLatestVersion(), Labels: labels})); labelErr != nil {
						return fmt.Errorf("prompt was created, but applying labels failed: %w", cmdutil.MapError(labelErr))
					}
				}
				object, convertErr := promptObject(created)
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, object); handled || printErr != nil {
					return printErr
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Created prompt %q (%s) with version 1.\n", created.GetName(), created.GetId())
				cmdutil.Next(cmd, "prompts", "get", created.GetId())
				return nil
			}
			if len(messages) == 1 {
				latest, latestErr := factory.Prompts().GetPromptVersion(cmd.Context(), connect.NewRequest(&promptsv1.GetPromptVersionRequest{PromptId: existing.GetId()}))
				if latestErr != nil {
					return cmdutil.MapError(latestErr)
				}
				previousCount := len(latest.Msg.GetVersion().GetMessages())
				if previousCount > 1 && !cmdutil.Confirm(cmd, fmt.Sprintf("The latest version has %d messages. Replace them with one message?", previousCount)) {
					return fmt.Errorf("prompt push cancelled; pass --yes to replace %d messages with one", previousCount)
				}
			}
			resp, err := factory.Prompts().CreatePromptVersion(cmd.Context(), connect.NewRequest(&promptsv1.CreatePromptVersionRequest{PromptId: existing.GetId(), Messages: messages, Config: config, CommitMessage: commitMessage, Labels: labels}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			object, err := versionObject(resp.Msg.GetVersion())
			if err != nil {
				return err
			}
			if handled, printErr := cmdutil.PrintStructured(cmd, object); handled || printErr != nil {
				return printErr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Pushed version %d of prompt %q.\n", resp.Msg.GetVersion().GetVersion(), existing.GetName())
			cmdutil.Next(cmd, "prompts", "versions", existing.GetId())
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "prompt text file, or - for stdin")
	cmd.Flags().StringVar(&role, "role", "user", "message role: system, user, or assistant")
	cmd.Flags().StringVar(&description, "description", "", "description for a new prompt")
	cmd.Flags().StringSliceVar(&tags, "tag", nil, "tag for a new prompt (repeatable)")
	cmd.Flags().StringVar(&commitMessage, "commit-message", "", "version commit message")
	cmd.Flags().StringSliceVar(&labels, "label", nil, "deployment label for a new version (repeatable)")
	cmd.Flags().StringVar(&configJSON, "config", "", "default inference config as a JSON object")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newVersionsCmd() *cobra.Command {
	var version int32
	var label string
	cmd := &cobra.Command{
		Use:   "versions <name|id>",
		Short: "List prompt versions",
		Long:  "List immutable versions of an Everstack prompt or inspect one version by number or label.",
		Example: "  " + strings.TrimSpace(`
  evs prompts versions support-reply
  evs prompts versions support-reply --version 3
  evs prompts versions prompt_123 --label production -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("version") && label != "" {
				return fmt.Errorf("use only one of --version or --label")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			prompt, err := resolvePrompt(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("version") || label != "" {
				if cmd.Flags().Changed("version") && version < 1 {
					return fmt.Errorf("--version must be greater than zero")
				}
				req := &promptsv1.GetPromptVersionRequest{PromptId: prompt.GetId()}
				if cmd.Flags().Changed("version") {
					req.Version = &version
				}
				if label != "" {
					req.Label = &label
				}
				resp, callErr := factory.Prompts().GetPromptVersion(cmd.Context(), connect.NewRequest(req))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				object, convertErr := versionObject(resp.Msg.GetVersion())
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, object); handled || printErr != nil {
					return printErr
				}
				return printVersion(cmd, summarizeVersion(resp.Msg.GetVersion()))
			}
			items := make([]*promptsv1.PromptVersion, 0)
			err = cmdutil.Paginate(promptPageSize, func(limit, offset int32) ([]*promptsv1.PromptVersion, error) {
				resp, callErr := factory.Prompts().ListPromptVersions(cmd.Context(), connect.NewRequest(&promptsv1.ListPromptVersionsRequest{PromptId: prompt.GetId(), Limit: &limit, Offset: &offset}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetVersions(), nil
			}, func(item *promptsv1.PromptVersion) bool {
				items = append(items, item)
				return true
			})
			if err != nil {
				return err
			}
			if cmdutil.OutputFlagSet(cmd) {
				objects, convertErr := versionObjects(items)
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"prompt_id": prompt.GetId(), "versions": objects}); handled || printErr != nil {
					return printErr
				}
			} else if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"prompt_id": prompt.GetId(), "versions": versionSummaries(items)}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Prompt %q has no versions yet. Push one with `evs prompts push %s -f <file>`.\n", prompt.GetName(), prompt.GetName())
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range versionSummaries(items) {
				rows = append(rows, []string{strconv.Itoa(int(item.Version)), strings.Join(item.Labels, ", "), item.CommitMessage, strconv.Itoa(item.MessageCount), item.CreatedAt})
			}
			printer.Table([]string{"VERSION", "LABELS", "COMMIT", "MESSAGES", "CREATED"}, rows)
			return nil
		},
	}
	cmd.Flags().Int32Var(&version, "version", 0, "inspect one version number")
	cmd.Flags().StringVar(&label, "label", "", "inspect the version assigned to a label")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <name|id>",
		Aliases: []string{"archive"},
		Short:   "Archive a prompt",
		Long:    "Archive one prompt and its versions in the Everstack prompt library.",
		Example: "  " + strings.TrimSpace(`
  evs prompts delete support-reply
  evs prompts delete prompt_123 --yes
  evs prompts archive support-reply --yes`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolvePrompt(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Archive prompt %q (%s) and all of its versions?", item.GetName(), item.GetId())) {
				return fmt.Errorf("prompt archival cancelled")
			}
			resp, err := factory.Prompts().DeletePrompt(cmd.Context(), connect.NewRequest(&promptsv1.DeletePromptRequest{Id: item.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if !resp.Msg.GetSuccess() {
				return fmt.Errorf("Everstack did not archive prompt %q: %s", item.GetName(), resp.Msg.GetMessage())
			}
			result := map[string]any{"id": item.GetId(), "name": item.GetName(), "archived": true}
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Archived prompt %q (%s).\n", item.GetName(), item.GetId())
			return nil
		},
	}
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func resolvePrompt(ctx context.Context, factory *client.Factory, value string) (*promptsv1.Prompt, error) {
	byName, err := factory.Prompts().GetPrompt(ctx, connect.NewRequest(&promptsv1.GetPromptRequest{Name: value}))
	if err == nil && byName.Msg.GetPrompt() != nil {
		return byName.Msg.GetPrompt(), nil
	}
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return nil, cmdutil.MapError(err)
	}
	byID, err := factory.Prompts().GetPrompt(ctx, connect.NewRequest(&promptsv1.GetPromptRequest{Id: value}))
	if err == nil && byID.Msg.GetPrompt() != nil {
		return byID.Msg.GetPrompt(), nil
	}
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return nil, cmdutil.MapError(err)
	}
	return nil, fmt.Errorf("prompt %q not found", value)
}

func findPromptByName(ctx context.Context, factory *client.Factory, name string) (*promptsv1.Prompt, error) {
	resp, err := factory.Prompts().GetPrompt(ctx, connect.NewRequest(&promptsv1.GetPromptRequest{Name: name}))
	if err == nil {
		return resp.Msg.GetPrompt(), nil
	}
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, nil
	}
	return nil, cmdutil.MapError(err)
}

func readFile(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("-f/--file is required")
	}
	if path == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read prompt text from stdin: %w", err)
		}
		return data, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read prompt file %q: %w", path, err)
	}
	return data, nil
}

type messageFile struct {
	Messages []struct {
		Role    string `json:"role" yaml:"role"`
		Content string `json:"content" yaml:"content"`
	} `json:"messages" yaml:"messages"`
}

func readMessages(cmd *cobra.Command, file, role string) ([]*promptsv1.PromptMessage, error) {
	content, err := readFile(cmd, file)
	if err != nil {
		return nil, err
	}
	extension := strings.ToLower(filepath.Ext(file))
	if extension != ".yaml" && extension != ".yml" && extension != ".json" {
		if strings.TrimSpace(string(content)) == "" {
			return nil, fmt.Errorf("prompt text cannot be empty")
		}
		return []*promptsv1.PromptMessage{{Role: role, Content: string(content)}}, nil
	}
	var input messageFile
	if err := yaml.Unmarshal(content, &input); err != nil {
		return nil, fmt.Errorf("parse prompt message file %q: %w", file, err)
	}
	if len(input.Messages) == 0 {
		return nil, fmt.Errorf("prompt message file %q requires a non-empty messages list", file)
	}
	messages := make([]*promptsv1.PromptMessage, 0, len(input.Messages))
	for index, message := range input.Messages {
		if message.Role != "system" && message.Role != "user" && message.Role != "assistant" {
			return nil, fmt.Errorf("message %d role must be system, user, or assistant", index+1)
		}
		if strings.TrimSpace(message.Content) == "" {
			return nil, fmt.Errorf("message %d content cannot be empty", index+1)
		}
		messages = append(messages, &promptsv1.PromptMessage{Role: message.Role, Content: message.Content})
	}
	return messages, nil
}

func parseConfig(value string) (*structpb.Struct, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return nil, fmt.Errorf("parse --config JSON: %w", err)
	}
	result, err := structpb.NewStruct(decoded)
	if err != nil {
		return nil, fmt.Errorf("convert --config JSON: %w", err)
	}
	return result, nil
}

func promptObject(item *promptsv1.Prompt) (map[string]any, error) {
	if item == nil {
		return map[string]any{}, nil
	}
	return protoObject(item, "prompt")
}

func versionObject(item *promptsv1.PromptVersion) (map[string]any, error) {
	if item == nil {
		return map[string]any{}, nil
	}
	return protoObject(item, "prompt version")
}

func protoObject(item proto.Message, label string) (map[string]any, error) {
	data, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(item)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", label, err)
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("decode %s output: %w", label, err)
	}
	return redactMap(object), nil
}

func promptObjects(items []*promptsv1.Prompt) ([]map[string]any, error) {
	objects := make([]map[string]any, 0, len(items))
	for _, item := range items {
		object, err := promptObject(item)
		if err != nil {
			return nil, err
		}
		objects = append(objects, object)
	}
	return objects, nil
}

func versionObjects(items []*promptsv1.PromptVersion) ([]map[string]any, error) {
	objects := make([]map[string]any, 0, len(items))
	for _, item := range items {
		object, err := versionObject(item)
		if err != nil {
			return nil, err
		}
		objects = append(objects, object)
	}
	return objects, nil
}

func summarizePrompt(item *promptsv1.Prompt) promptSummary {
	if item == nil {
		return promptSummary{}
	}
	return promptSummary{ID: item.GetId(), Name: item.GetName(), Description: item.GetDescription(), Tags: append([]string(nil), item.GetTags()...), LatestVersion: item.GetLatestVersion(), VersionCount: item.GetVersionCount(), Labels: item.GetLabels(), CreatedAt: timestamp(item.GetCreatedAt()), UpdatedAt: timestamp(item.GetUpdatedAt()), ArchivedAt: timestamp(item.GetArchivedAt())}
}

func promptSummaries(items []*promptsv1.Prompt) []promptSummary {
	result := make([]promptSummary, 0, len(items))
	for _, item := range items {
		result = append(result, summarizePrompt(item))
	}
	return result
}

func summarizeVersion(item *promptsv1.PromptVersion) versionSummary {
	if item == nil {
		return versionSummary{}
	}
	return versionSummary{ID: item.GetId(), Version: item.GetVersion(), Labels: append([]string(nil), item.GetLabels()...), CommitMessage: item.GetCommitMessage(), CreatedBy: item.GetCreatedBy(), CreatedAt: timestamp(item.GetCreatedAt()), MessageCount: len(item.GetMessages())}
}

func versionSummaries(items []*promptsv1.PromptVersion) []versionSummary {
	result := make([]versionSummary, 0, len(items))
	for _, item := range items {
		result = append(result, summarizeVersion(item))
	}
	return result
}

func printPrompt(cmd *cobra.Command, item promptSummary) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{{"ID", item.ID}, {"Name", item.Name}, {"Description", item.Description}, {"Tags", strings.Join(item.Tags, ", ")}, {"Latest version", fmt.Sprint(item.LatestVersion)}, {"Version count", fmt.Sprint(item.VersionCount)}, {"Created", item.CreatedAt}, {"Updated", item.UpdatedAt}})
	return nil
}

func printVersion(cmd *cobra.Command, item versionSummary) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{{"ID", item.ID}, {"Version", fmt.Sprint(item.Version)}, {"Labels", strings.Join(item.Labels, ", ")}, {"Commit", item.CommitMessage}, {"Messages", fmt.Sprint(item.MessageCount)}, {"Created by", item.CreatedBy}, {"Created", item.CreatedAt}})
	return nil
}

func redactMap(values map[string]any) map[string]any {
	redacted := make(map[string]any, len(values))
	for key, value := range values {
		if looksSecret(key) {
			redacted[key] = "[REDACTED]"
			continue
		}
		switch typed := value.(type) {
		case map[string]any:
			redacted[key] = redactMap(typed)
		case []any:
			items := make([]any, 0, len(typed))
			for _, item := range typed {
				if nested, ok := item.(map[string]any); ok {
					items = append(items, redactMap(nested))
				} else {
					items = append(items, item)
				}
			}
			redacted[key] = items
		default:
			redacted[key] = value
		}
	}
	return redacted
}

func looksSecret(key string) bool {
	lower := strings.ToLower(key)
	return strings.Contains(lower, "authorization") || strings.Contains(lower, "api-key") || strings.Contains(lower, "api_key") || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password")
}

func timestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format("2006-01-02T15:04:05Z")
}

func quiet(parent *cobra.Command) {
	for _, child := range parent.Commands() {
		child.SilenceUsage = true
		child.SilenceErrors = true
		quiet(child)
	}
}
