package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	alertsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

const maxDefinitionSize = 1024 * 1024

func newFactory(cmd *cobra.Command) (*client.Factory, cliruntime.Session, error) {
	return cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
}

func readDefinition(path string, target any) error {
	if path == "" {
		return nil
	}
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("open definition: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDefinitionSize+1))
	if err != nil {
		return fmt.Errorf("read definition: %w", err)
	}
	if len(data) > maxDefinitionSize {
		return fmt.Errorf("definition is larger than 1 MiB")
	}
	if json.Valid(data) {
		if err := json.Unmarshal(data, target); err != nil {
			return fmt.Errorf("parse JSON definition: %w", err)
		}
		return nil
	}
	if err := yaml.Unmarshal(data, target); err != nil {
		return fmt.Errorf("parse YAML definition: %w", err)
	}
	return nil
}

func toStruct(value map[string]any) (*structpb.Struct, error) {
	if len(value) == 0 {
		return nil, nil
	}
	result, err := structpb.NewStruct(value)
	if err != nil {
		return nil, fmt.Errorf("invalid structured value: %w", err)
	}
	return result, nil
}

func parseCategory(value string) (alertsv1.AlertCategory, error) {
	switch strings.ToLower(value) {
	case "", "unspecified":
		return alertsv1.AlertCategory_ALERT_CATEGORY_UNSPECIFIED, nil
	case "performance":
		return alertsv1.AlertCategory_ALERT_CATEGORY_PERFORMANCE, nil
	case "cost":
		return alertsv1.AlertCategory_ALERT_CATEGORY_COST, nil
	case "provider":
		return alertsv1.AlertCategory_ALERT_CATEGORY_PROVIDER, nil
	case "custom":
		return alertsv1.AlertCategory_ALERT_CATEGORY_CUSTOM, nil
	default:
		return 0, fmt.Errorf("category must be performance, cost, provider, or custom")
	}
}

func parseSeverity(value string) (alertsv1.AlertSeverity, error) {
	switch strings.ToLower(value) {
	case "", "unspecified":
		return alertsv1.AlertSeverity_ALERT_SEVERITY_UNSPECIFIED, nil
	case "critical":
		return alertsv1.AlertSeverity_ALERT_SEVERITY_CRITICAL, nil
	case "warning":
		return alertsv1.AlertSeverity_ALERT_SEVERITY_WARNING, nil
	case "info":
		return alertsv1.AlertSeverity_ALERT_SEVERITY_INFO, nil
	default:
		return 0, fmt.Errorf("severity must be critical, warning, or info")
	}
}

func parseOperator(value string) (alertsv1.ComparisonOperator, error) {
	switch strings.ToLower(value) {
	case "gt", ">":
		return alertsv1.ComparisonOperator_COMPARISON_OPERATOR_GT, nil
	case "lt", "<":
		return alertsv1.ComparisonOperator_COMPARISON_OPERATOR_LT, nil
	case "gte", ">=":
		return alertsv1.ComparisonOperator_COMPARISON_OPERATOR_GTE, nil
	case "lte", "<=":
		return alertsv1.ComparisonOperator_COMPARISON_OPERATOR_LTE, nil
	default:
		return 0, fmt.Errorf("operator must be gt, lt, gte, or lte")
	}
}

func parseTargetType(value string) (alertsv1.NotificationTargetType, error) {
	switch strings.ToLower(value) {
	case "channel":
		return alertsv1.NotificationTargetType_NOTIFICATION_TARGET_TYPE_CHANNEL, nil
	case "webhook":
		return alertsv1.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK, nil
	case "email":
		return alertsv1.NotificationTargetType_NOTIFICATION_TARGET_TYPE_EMAIL, nil
	default:
		return 0, fmt.Errorf("type must be channel, webhook, or email")
	}
}

func enumName(value, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(value, prefix))
}

func readSecret(cmd *cobra.Command, filePath, prompt string) (string, error) {
	if filePath != "" {
		data, err := os.ReadFile(filepath.Clean(filePath))
		if err != nil {
			return "", fmt.Errorf("read secret file: %w", err)
		}
		return strings.TrimSpace(string(data)), nil
	}
	input := cmd.InOrStdin()
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), prompt)
		secret, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", fmt.Errorf("read secret: %w", err)
		}
		return strings.TrimSpace(string(secret)), nil
	}
	data, err := io.ReadAll(io.LimitReader(input, maxDefinitionSize+1))
	if err != nil {
		return "", fmt.Errorf("read secret from stdin: %w", err)
	}
	if len(data) > maxDefinitionSize {
		return "", fmt.Errorf("secret from stdin is too long")
	}
	return strings.TrimSpace(string(data)), nil
}

func maskURL(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "[masked]"
	}
	return parsed.Scheme + "://" + parsed.Host + "/***"
}

func redactError(err error, secrets ...string) error {
	mapped := cmdutil.MapError(err)
	message := mapped.Error()
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	return errors.New(message)
}
