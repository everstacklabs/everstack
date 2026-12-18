// Package projects groups existing sandbox resources without owning their lifecycle.
package projects

import (
	"context"
	_ "embed"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type Environment struct {
	Issues     *Issues     `json:"issues,omitempty"`
	Traffic    *Traffic    `json:"traffic,omitempty"`
	Activity   []Activity  `json:"activity,omitempty"`
	ID         string      `json:"id"`
	Slug       string      `json:"slug"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"`
	Project    Project     `json:"project"`
	Components []Component `json:"components"`
	Links      []Link      `json:"links"`
	Truncated  bool        `json:"truncated"`
}

type Component struct {
	ID             string       `json:"id"`
	Slug           string       `json:"slug"`
	Name           string       `json:"name"`
	Kind           string       `json:"kind"`
	Placement      string       `json:"placement"`
	BucketID       string       `json:"bucket_id,omitempty" db:"bucket_id"`
	PlacementID    string       `json:"placement_id,omitempty" db:"placement_id"`
	ProductID      string       `json:"product_id,omitempty" db:"-"`
	Product        any          `json:"product,omitempty" db:"-"`
	State          string       `json:"state,omitempty" db:"-"`
	Usage          *BucketUsage `json:"usage,omitempty" db:"-"`
	SandboxID      string       `json:"sandbox_id,omitempty" db:"sandbox_id"`
	ServiceID      string       `json:"service_id,omitempty" db:"service_id"`
	DatabaseStatus string       `json:"database_status,omitempty" db:"database_status"`
	App            *App         `json:"app,omitempty" db:"-"`
}

type App struct {
	ServingRelease string     `json:"serving_release,omitempty" db:"serving_release"`
	PendingRelease string     `json:"pending_release,omitempty" db:"pending_release"`
	LastFailure    string     `json:"last_failure,omitempty" db:"last_failure"`
	FailedAt       *time.Time `json:"failed_at,omitempty" db:"failed_at"`
	URL            string     `json:"url,omitempty" db:"-"`
	VerifiedDomain string     `json:"verified_domain,omitempty" db:"verified_domain"`
	Healthy        *bool      `json:"healthy,omitempty"`
	CheckedAt      *time.Time `json:"checked_at,omitempty" db:"checked_at"`
	Targets        int        `json:"targets"`
	Ready          int        `json:"ready"`
}

type Link struct {
	ComponentID string `json:"component_id"`
	ServiceID   string `json:"service_id"`
	State       string `json:"state"`
	Outside     bool   `json:"outside_environment,omitempty"`
}

const componentLimit = 200

//go:embed environment.sql
var environmentTemplate string

var (
	environmentSQL       = strings.Replace(environmentTemplate, "{{definitions}}", legacyDefinitions, 1)
	bucketEnvironmentSQL = strings.Replace(environmentTemplate, "{{definitions}}", visibleDefinitions, 1)
)

type environmentRow struct {
	Project         `json:"-"`
	Component       `json:"-"`
	App             `json:"-"`
	EnvironmentName string `db:"environment_name"`
	Label           string
	LinkedService   string `db:"linked_service"`
	LinkState       string `db:"link_state"`
	Outside         bool
}

var publicLabel = regexp.MustCompile(`^app-[a-f0-9]{32}$`)
var publicHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$`)

func publicDomain(host string) bool {
	if len(host) > 253 || !publicHost.MatchString(host) {
		return false
	}
	for _, suffix := range []string{".local", ".localhost", ".internal", ".svc", ".lan"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

func publicURL(config previewurl.Config, label string) string {
	if !publicDomain(config.BaseDomain) || len(label)+1+len(config.BaseDomain) > 253 {
		return ""
	}
	if config.ListenPort != "" {
		port, err := strconv.ParseUint(config.ListenPort, 10, 16)
		if err != nil || port == 0 || len(config.ListenPort) > 5 {
			return ""
		}
	}
	return previewurl.SubdomainURL(config, label)
}

// Limit components before expanding saved and serving references so no
// component is split at the cap.
func (s *Store) environmentMap(ctx context.Context, db sqlx.QueryerContext, tenant, project, environment string, view productView) (Environment, error) {
	out := Environment{Slug: environment, Kind: "production", Components: []Component{}, Links: []Link{}}
	query := environmentSQL
	args := []any{tenant, project, environment, componentLimit + 1}
	if view.on() {
		query = bucketEnvironmentSQL
		args = append(args, view.cell, pq.Array(view.kinds()))
	}
	rows, err := db.QueryxContext(ctx, query, args...)
	if err != nil {
		return Environment{}, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		var row environmentRow
		if err := rows.StructScan(&row); err != nil {
			return Environment{}, err
		}
		out.Project, out.ID, out.Name = row.Project, row.ProductionID, row.EnvironmentName
		c := row.Component
		if c.ID == "" {
			continue
		}
		if c.ID != last {
			if len(out.Components) == componentLimit {
				out.Truncated = true
				break
			}
			last = c.ID
			if c.SandboxID != "" && row.Label == "" {
				c.Kind = "sandbox"
			}
			if row.Label != "" {
				if strings.HasPrefix(row.Label, "worker-") {
					c.Kind = "worker"
				} else if publicLabel.MatchString(row.Label) {
					c.Kind = "app"
					row.App.URL = publicURL(s.Domain, row.Label)
				}
				if c.Kind != "app" || !publicDomain(row.VerifiedDomain) {
					row.VerifiedDomain = ""
				}
				c.App = &row.App
			}
			out.Components = append(out.Components, c)
		}
		if row.LinkedService != "" {
			out.Links = append(out.Links, Link{ComponentID: c.ID, ServiceID: row.LinkedService, State: row.LinkState, Outside: row.Outside})
		}
	}
	if err := rows.Err(); err != nil {
		return Environment{}, err
	}
	if out.ID == "" {
		return Environment{}, ErrNotFound
	}
	return out, nil
}
