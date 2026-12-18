// Package api implements descriptor-driven access to Everstack RPCs.
package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

type listMethodOutput struct {
	Method    string `json:"method" yaml:"method"`
	Streaming string `json:"streaming" yaml:"streaming"`
}

// New creates the `evs api` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "api",
		Short: "Inspect and call Everstack APIs",
		Long:  "List, describe, and call Everstack RPCs from protobuf descriptors linked into the CLI.",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newDescribeCmd())
	cmd.AddCommand(newCallCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list [filter]",
		Short: "List API services and methods",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) == 1 {
				filter = strings.ToLower(args[0])
			}
			items := make([]listMethodOutput, 0)
			for _, method := range registryMethods() {
				if method.denied != nil {
					continue
				}
				name := method.displayName()
				if filter != "" && !strings.Contains(strings.ToLower(name), filter) && !strings.Contains(strings.ToLower(method.fullName()), filter) {
					continue
				}
				items = append(items, listMethodOutput{Method: name, Streaming: method.streamingKind()})
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"methods": items}); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.Method, item.Streaming})
			}
			printer.Table([]string{"METHOD", "STREAMING"}, rows)
			return nil
		},
	}
}

func newDescribeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "describe <service>/<method>",
		Short: "Describe an API method",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			method, err := resolveMethod(registryMethods(), args[0])
			if err != nil {
				return err
			}
			skeleton := exampleJSONSkeleton(method.method.Input(), map[protoreflect.FullName]bool{}, 0)
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{
				"method": method.displayName(), "full_name": method.fullName(), "streaming": method.streamingKind(),
				"request": messageShape(method.method.Input()), "response": messageShape(method.method.Output()), "example": skeleton,
			}); handled {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Method: %s\n", method.displayName())
			fmt.Fprintf(cmd.OutOrStdout(), "Full name: %s\n", method.fullName())
			fmt.Fprintf(cmd.OutOrStdout(), "Streaming: %s\n\n", method.streamingKind())
			printMessageShape(cmd, "Request", method.method.Input())
			fmt.Fprintln(cmd.OutOrStdout())
			printMessageShape(cmd, "Response", method.method.Output())
			fmt.Fprintln(cmd.OutOrStdout(), "\nExample JSON request:")
			encoded, err := json.MarshalIndent(skeleton, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(encoded))
			return nil
		},
	}
}

func messageShape(message protoreflect.MessageDescriptor) map[string]any {
	fields := message.Fields()
	items := make([]map[string]string, 0, fields.Len())
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		items = append(items, map[string]string{"name": string(field.Name()), "type": fieldType(field), "comment": descriptorComment(field)})
	}
	return map[string]any{"name": string(message.FullName()), "fields": items}
}

func printMessageShape(cmd *cobra.Command, label string, message protoreflect.MessageDescriptor) {
	fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", label, message.FullName())
	fields := message.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		line := fmt.Sprintf("  %s: %s", field.Name(), fieldType(field))
		if comment := descriptorComment(field); comment != "" {
			line += "  # " + comment
		}
		fmt.Fprintln(cmd.OutOrStdout(), line)
	}
}

func fieldType(field protoreflect.FieldDescriptor) string {
	var valueType string
	switch field.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		valueType = string(field.Message().FullName())
	case protoreflect.EnumKind:
		valueType = string(field.Enum().FullName())
	default:
		valueType = field.Kind().String()
	}
	if field.IsMap() {
		return fmt.Sprintf("map<%s, %s>", field.MapKey().Kind(), fieldType(field.MapValue()))
	}
	if field.IsList() {
		return "repeated " + valueType
	}
	if field.HasOptionalKeyword() {
		return "optional " + valueType
	}
	return valueType
}

func descriptorComment(descriptor protoreflect.Descriptor) string {
	location := descriptor.ParentFile().SourceLocations().ByDescriptor(descriptor)
	comment := strings.TrimSpace(location.LeadingComments)
	if comment == "" {
		comment = strings.TrimSpace(location.TrailingComments)
	}
	return strings.Join(strings.Fields(comment), " ")
}

func exampleJSONSkeleton(message protoreflect.MessageDescriptor, visiting map[protoreflect.FullName]bool, depth int) map[string]any {
	if depth >= 4 || visiting[message.FullName()] {
		return map[string]any{}
	}
	visiting[message.FullName()] = true
	defer delete(visiting, message.FullName())

	result := make(map[string]any, message.Fields().Len())
	fields := message.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		if field.IsMap() {
			result[field.JSONName()] = map[string]any{}
			continue
		}
		value := exampleJSONValue(field, visiting, depth+1)
		if field.IsList() {
			result[field.JSONName()] = []any{value}
		} else {
			result[field.JSONName()] = value
		}
	}
	return result
}

func exampleJSONValue(field protoreflect.FieldDescriptor, visiting map[protoreflect.FullName]bool, depth int) any {
	switch field.Kind() {
	case protoreflect.BoolKind:
		return false
	case protoreflect.EnumKind:
		if field.Enum().Values().Len() == 0 {
			return ""
		}
		return string(field.Enum().Values().Get(0).Name())
	case protoreflect.StringKind:
		return ""
	case protoreflect.BytesKind:
		return ""
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return exampleJSONSkeleton(field.Message(), visiting, depth)
	default:
		return 0
	}
}

func validateRequestJSON(method methodInfo, data []byte) ([]byte, error) {
	message := dynamicpb.NewMessage(method.method.Input())
	if err := (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal(data, message); err != nil {
		return nil, fmt.Errorf("invalid request JSON for %s: %w", method.displayName(), err)
	}
	encoded, err := (protojson.MarshalOptions{UseProtoNames: false}).Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode request JSON: %w", err)
	}
	return encoded, nil
}
