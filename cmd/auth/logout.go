package auth

import (
	"fmt"
	"os"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/spf13/cobra"
)

func newLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Log out and clear stored credentials",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := clicfg.Load()
			if err != nil {
				return err
			}

			tok, err := credentials.Load(cfg.ActiveContext)
			if err != nil {
				return err
			}

			// Best-effort server-side sign-out (don't fail if the server is unreachable).
			if !tok.IsEmpty() {
				resolved := clicfg.Resolve(cfg, "", "", "", "", "")
				f := client.New(client.Options{
					APIURL:      resolved.APIURL,
					AccessToken: tok.AccessToken,
					APIKey:      tok.APIKey,
				})
				_, _ = f.Auth().SignOut(cmd.Context(), connect.NewRequest(&authv1.SignOutRequest{}))
			}

			if err := credentials.Delete(cfg.ActiveContext); err != nil {
				return fmt.Errorf("clear credentials: %w", err)
			}

			fmt.Fprintln(os.Stdout, "Logged out.")
			return nil
		},
	}
}
