package backfill

import (
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/spf13/cobra"
)

// NewCredentialBackfillCommand inventories by default. Applying requires an
// independent keyring and preserves concurrent writes with row locks.
func NewCredentialBackfillCommand() *cobra.Command {
	var dsn string
	var batch int
	var apply bool
	cmd := &cobra.Command{
		Use: "backfill-credentials", Hidden: true,
		Short: "Inventory or rewrap stored GitHub App and OpenAI agent credentials",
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
				c, err := encryption.LoadCredentialCipher(true, apikey.GetSecret())
				if err != nil {
					return err
				}
				changed, err = encryption.BackfillCredentials(ctx, conn.RW, c, batch)
				if err != nil {
					return fmt.Errorf("rewrapped=%d: %w", changed, err)
				}
			}
			counts, err := encryption.InventoryCredentials(ctx, conn.RW)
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
