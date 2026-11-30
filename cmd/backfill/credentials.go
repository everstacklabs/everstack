package backfill

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/jmoiron/sqlx"
	"github.com/spf13/cobra"
)

// NewCredentialBackfillCommand inventories by default. Applying requires an
// independent keyring and preserves concurrent writes with row locks.
func NewCredentialBackfillCommand() *cobra.Command {
	return credentialBackfillCommand("backfill-credentials", "Inventory or rewrap stored GitHub App and OpenAI agent credentials", encryption.InventoryCredentials,
		func(ctx context.Context, db *sqlx.DB, batch int) (int64, error) {
			c, err := encryption.LoadCredentialCipher(true, apikey.GetSecret())
			if err != nil {
				return 0, err
			}
			return encryption.BackfillCredentials(ctx, db, c, batch)
		})
}

func NewProviderCredentialBackfillCommand() *cobra.Command {
	return credentialBackfillCommand("backfill-provider-credentials", "Inventory or encrypt stored provider configuration and pool keys", encryption.InventoryProviderCredentials,
		func(ctx context.Context, db *sqlx.DB, batch int) (int64, error) {
			c, err := encryption.LoadProviderCredentialCipher(apikey.GetSecret())
			if err != nil {
				return 0, err
			}
			return encryption.BackfillProviderCredentials(ctx, db, c, batch)
		})
}

func credentialBackfillCommand(use, short string, inventory func(context.Context, *sqlx.DB) (encryption.CredentialInventory, error), rewrap func(context.Context, *sqlx.DB, int) (int64, error)) *cobra.Command {
	var dsn string
	var batch int
	var apply bool
	cmd := &cobra.Command{
		Use: use, Hidden: true,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if batch < 1 || batch > 1000 {
				return fmt.Errorf("batch must be between 1 and 1000")
			}
			resolved := resolvePostgresDSN(dsn)
			if resolved == "" {
				return fmt.Errorf("database.postgres.dsn is required")
			}
			ctx := cmd.Context()
			conn, err := database.Open(ctx, database.Config{Type: database.TypePostgres, DSN: resolved})
			if err != nil {
				return fmt.Errorf("cannot connect to credential database")
			}
			defer conn.Close(ctx)
			var changed int64
			if apply {
				changed, err = rewrap(ctx, conn.RW, batch)
				if err != nil {
					return fmt.Errorf("rewrapped=%d: %w", changed, err)
				}
			}
			counts, err := inventory(ctx, conn.RW)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Applied   bool                           `json:"applied"`
				Rewrapped int64                          `json:"rewrapped"`
				Inventory encryption.CredentialInventory `json:"inventory"`
			}{apply, changed, counts})
		},
	}
	cmd.Flags().StringVar(&dsn, "dsn", "", "override database connection string (prefer config or environment)")
	cmd.Flags().IntVar(&batch, "batch", 100, "maximum locked rows per transaction, up to 1000")
	cmd.Flags().BoolVar(&apply, "apply", false, "rewrap credentials; default is read-only inventory")
	return cmd
}
