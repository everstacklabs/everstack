package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/spf13/cobra"
)

const maxAPIResponseBytes = 64 << 20

// destructiveMethodPrefixes are method name prefixes that need --yes or an
// interactive confirmation: they remove, stop or roll back something.
var destructiveMethodPrefixes = []string{
	"Delete", "Remove", "Destroy", "Revoke", "Purge", "Reset",
	"Unregister", "Terminate", "Stop", "Kill", "Cancel", "Deactivate", "Restore",
}

func newCallCmd() *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "call <service>/<method>",
		Short: "Call a unary API method with JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			method, err := resolveMethod(registryMethods(), args[0])
			if err != nil {
				return err
			}
			if method.method.IsStreamingClient() && method.method.IsStreamingServer() {
				return fmt.Errorf("%s is bidirectional streaming and is not supported by `evs api call`", method.displayName())
			}
			if method.method.IsStreamingClient() {
				return fmt.Errorf("%s is client-streaming and is not supported by `evs api call`", method.displayName())
			}
			if method.method.IsStreamingServer() {
				return fmt.Errorf("%s is server-streaming and is not supported by `evs api call` yet", method.displayName())
			}
			if isDestructiveMethod(string(method.method.Name())) && !cmdutil.Confirm(cmd, fmt.Sprintf("Call destructive API method %s?", method.displayName())) {
				return fmt.Errorf("cancelled")
			}
			body, err := readRequestData(cmd, data)
			if err != nil {
				return err
			}
			body, err = validateRequestJSON(method, body)
			if err != nil {
				return err
			}
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 30*time.Second)
			if err != nil {
				return err
			}
			url := strings.TrimRight(factory.APIURL(), "/") + "/" + method.fullName()
			req, err := http.NewRequestWithContext(cmd.Context(), http.MethodPost, url, bytes.NewReader(body))
			if err != nil {
				return err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Connect-Protocol-Version", "1")
			resp, err := factory.HTTPClient().Do(req)
			if err != nil {
				return cmdutil.MapError(err)
			}
			defer resp.Body.Close()
			responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes+1))
			if err != nil {
				return err
			}
			if len(responseBody) > maxAPIResponseBytes {
				return fmt.Errorf("API response exceeded %d bytes", maxAPIResponseBytes)
			}
			if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
				return cmdutil.MapError(connectErrorFromResponse(resp.StatusCode, responseBody))
			}
			var value any
			if err := json.Unmarshal(responseBody, &value); err != nil {
				return fmt.Errorf("server returned invalid JSON: %w", err)
			}
			pretty, err := json.MarshalIndent(value, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(pretty))
			return nil
		},
	}
	cmd.Flags().StringVarP(&data, "data", "d", "{}", "JSON request body, @file, or @- for stdin")
	return cmd
}

func readRequestData(cmd *cobra.Command, data string) ([]byte, error) {
	if data == "@-" {
		body, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read request JSON from stdin: %w", err)
		}
		return body, nil
	}
	if strings.HasPrefix(data, "@") {
		path := strings.TrimPrefix(data, "@")
		if path == "" {
			return nil, fmt.Errorf("request data file path is empty")
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read request JSON from %s: %w", path, err)
		}
		return body, nil
	}
	return []byte(data), nil
}

func isDestructiveMethod(name string) bool {
	for _, prefix := range destructiveMethodPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func connectErrorFromResponse(status int, body []byte) error {
	var payload struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &payload)
	message := strings.TrimSpace(payload.Message)
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return connect.NewError(connectCode(payload.Code, status), errors.New(message))
}

func connectCode(code string, status int) connect.Code {
	switch strings.ToLower(code) {
	case "invalid_argument":
		return connect.CodeInvalidArgument
	case "unauthenticated":
		return connect.CodeUnauthenticated
	case "permission_denied":
		return connect.CodePermissionDenied
	case "not_found":
		return connect.CodeNotFound
	case "already_exists":
		return connect.CodeAlreadyExists
	case "resource_exhausted":
		return connect.CodeResourceExhausted
	case "unavailable":
		return connect.CodeUnavailable
	}
	switch status {
	case http.StatusBadRequest:
		return connect.CodeInvalidArgument
	case http.StatusUnauthorized:
		return connect.CodeUnauthenticated
	case http.StatusForbidden:
		return connect.CodePermissionDenied
	case http.StatusNotFound:
		return connect.CodeNotFound
	case http.StatusConflict:
		return connect.CodeAlreadyExists
	case http.StatusTooManyRequests:
		return connect.CodeResourceExhausted
	case http.StatusServiceUnavailable:
		return connect.CodeUnavailable
	default:
		return connect.CodeUnknown
	}
}
