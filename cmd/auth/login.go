package auth

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/spf13/cobra"
)

func newLoginCmd() *cobra.Command {
	var apiKey string
	var apiURL string

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate with Everstack",
		Long: `Authenticate with Everstack.

Without flags, initiates a browser-based device authorization flow (RFC 8628):
  1. A user code is displayed
  2. Your browser opens the Everstack login page
  3. After you approve, the CLI stores your access token

For CI/automation, pass --api-key to skip the browser flow.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := clicfg.Load()
			if err != nil {
				return err
			}

			if apiURL == "" {
				apiURL = os.Getenv("EVS_API_URL")
			}
			if apiURL == "" {
				resolved := clicfg.Resolve(cfg, "", "", "", "", "")
				apiURL = resolved.APIURL
			}

			if apiKey != "" {
				return loginWithAPIKey(cmd.Context(), cfg, apiURL, apiKey)
			}
			return loginWithDeviceAuth(cmd.Context(), cfg, apiURL)
		},
	}

	cmd.Flags().StringVar(&apiKey, "api-key", "", "authenticate with an API key instead of browser (env: EVS_API_KEY)")
	cmd.Flags().StringVar(&apiURL, "api-url", "", "Everstack API URL (env: EVS_API_URL)")
	return cmd
}

func loginWithAPIKey(ctx context.Context, cfg *clicfg.Config, apiURL, apiKey string) error {
	f := client.New(client.Options{APIURL: apiURL, APIKey: apiKey})
	who, err := f.Whoami(ctx)
	if err != nil {
		return fmt.Errorf("could not validate API key: %w", err)
	}

	tok := credentials.Token{
		APIKey:  apiKey,
		OrgID:   who.OrgID,
		OrgSlug: who.OrgSlug,
		UserID:  who.UserID,
		Email:   who.Email,
	}
	if err := credentials.Save(cfg.ActiveContext, tok); err != nil {
		return fmt.Errorf("save credentials: %w", err)
	}

	fmt.Fprintf(os.Stdout, "Logged in as %s (%s)\n", who.Email, who.OrgSlug)
	return nil
}

func loginWithDeviceAuth(ctx context.Context, cfg *clicfg.Config, apiURL string) error {
	// Use an unauthenticated factory just to reach the auth service.
	f := client.New(client.Options{APIURL: apiURL})
	authClient := f.Auth()

	initResp, err := authClient.CreateDeviceAuthorization(ctx, connect.NewRequest(&authv1.CreateDeviceAuthorizationRequest{}))
	if err != nil {
		return fmt.Errorf("start device auth: %w", err)
	}
	msg := initResp.Msg

	verificationURI := msg.GetVerificationUri()
	userCode := msg.GetUserCode()
	deviceCode := msg.GetDeviceCode()
	interval := int(msg.GetInterval())
	if interval <= 0 {
		interval = 5
	}

	fmt.Fprintf(os.Stdout, "\nOpen this URL in your browser:\n\n  %s\n\nEnter code: %s\n\nWaiting for authorization...\n", verificationURI, userCode)
	openBrowser(verificationURI)

	// Poll until approved, expired, or context cancelled.
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			pollResp, err := authClient.ExchangeDeviceCode(ctx, connect.NewRequest(&authv1.ExchangeDeviceCodeRequest{
				DeviceCode: deviceCode,
			}))
			if err != nil {
				// authorization_pending is expected while user hasn't approved yet.
				if isAuthPending(err) {
					continue
				}
				return fmt.Errorf("device code exchange: %w", err)
			}

			result := pollResp.Msg
			if result.GetStatus() == "authorization_pending" || result.GetStatus() == "slow_down" {
				continue
			}
			if result.GetAccessToken() == "" {
				return fmt.Errorf("login failed: no access token returned (status: %s)", result.GetStatus())
			}

			tok := credentials.Token{
				AccessToken: result.GetAccessToken(),
				OrgID:       result.GetOrgId(),
				OrgSlug:     result.GetOrgSlug(),
				UserID:      result.GetUserId(),
				Email:       result.GetUserEmail(),
			}
			if err := credentials.Save(cfg.ActiveContext, tok); err != nil {
				return fmt.Errorf("save credentials: %w", err)
			}

			// Cache org slug into the active context config if not already set.
			if result.GetOrgSlug() != "" {
				active := cfg.ActiveCtx()
				if active.OrgSlug == "" {
					active.OrgSlug = result.GetOrgSlug()
					cfg.SetContext(cfg.ActiveContext, active)
					_ = clicfg.Save(cfg)
				}
			}

			fmt.Fprintf(os.Stdout, "Logged in as %s (%s)\n", result.GetUserEmail(), result.GetOrgSlug())
			return nil
		}
	}
}

func openBrowser(url string) {
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
		args = []string{url}
	case "linux":
		cmd = "xdg-open"
		args = []string{url}
	case "windows":
		cmd = "cmd"
		args = []string{"/c", "start", url}
	default:
		return
	}
	_ = exec.Command(cmd, args...).Start()
}

func isAuthPending(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "authorization_pending") || strings.Contains(msg, "slow_down")
}
