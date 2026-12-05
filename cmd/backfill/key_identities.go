package backfill

import (
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/services/keyidentity"
	"github.com/spf13/cobra"
)

func NewAPIKeyIdentityBackfillCommand() *cobra.Command {
	var dsn string
	var batch int
	var apply bool
	cmd := &cobra.Command{Use: "backfill-api-key-identities", Hidden: true,
		Short: "Inventory or migrate legacy API-key ownership and audit principals", Args: cobra.NoArgs,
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
				return fmt.Errorf("cannot connect to identity database")
			}
			defer conn.Close(ctx)
			var changed int64
			if apply {
				changed, err = keyidentity.BackfillPrincipals(ctx, conn.RW, batch)
				if err != nil {
					return fmt.Errorf("migrated=%d: %w", changed, err)
				}
			}
			counts, err := keyidentity.InventoryPrincipals(ctx, conn.RW)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Applied   bool                  `json:"applied"`
				Migrated  int64                 `json:"migrated"`
				Inventory keyidentity.Inventory `json:"inventory"`
			}{apply, changed, counts})
		},
	}
	cmd.Flags().StringVar(&dsn, "dsn", "", "override database connection string (prefer environment)")
	cmd.Flags().IntVar(&batch, "batch", 100, "maximum aliases per transaction, up to 1000")
	cmd.Flags().BoolVar(&apply, "apply", false, "migrate principals; default is read-only inventory")
	return cmd
}
