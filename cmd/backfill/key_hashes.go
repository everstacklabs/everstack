package backfill

import (
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/spf13/cobra"
)

// Hashes cannot be backfilled without the presented key. Report remaining
// versions without printing credentials, digests, key IDs or tenant identities.
func NewAPIKeyHashInventoryCommand() *cobra.Command {
	var dsn string
	cmd := &cobra.Command{Use: "inventory-api-key-hashes", Hidden: true, Short: "Count API and deployment keys by hash version", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved := resolvePostgresDSN(dsn)
			if resolved == "" {
				return fmt.Errorf("database.postgres.dsn is required")
			}
			ctx := cmd.Context()
			conn, err := database.Open(ctx, database.Config{Type: database.TypePostgres, DSN: resolved})
			if err != nil {
				return fmt.Errorf("cannot connect to key inventory database")
			}
			defer conn.Close(ctx)
			type count struct {
				Kind    string `db:"kind" json:"kind"`
				Version int64  `db:"hash_version" json:"hash_version"`
				Active  bool   `db:"active" json:"active"`
				Count   int64  `db:"count" json:"count"`
			}
			rows := []count{}
			err = conn.RW.SelectContext(ctx, &rows, `SELECT CASE WHEN surfaces IS NULL THEN 'api' ELSE 'bot' END AS kind,hash_version,NOT COALESCE(revoked,false) AS active,count(*) FROM api_keys GROUP BY 1,2,3
                UNION ALL SELECT 'deployment',COALESCE(v.hash_version,0),k.is_active AND (k.expires_at IS NULL OR k.expires_at>now()),count(*) FROM agent_deployment_keys k LEFT JOIN agent_deployment_key_hash_versions v ON v.key_id=k.id GROUP BY 1,2,3 ORDER BY 1,2,3`)
			if err != nil {
				return fmt.Errorf("cannot inventory API key hash versions")
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(rows)
		},
	}
	cmd.Flags().StringVar(&dsn, "dsn", "", "override database connection string (prefer environment)")
	return cmd
}
