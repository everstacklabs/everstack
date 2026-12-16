package projects

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
)

func reservedProjectSlug(slug string) bool {
	return slug == "apps" || slug == "databases"
}

func validProjectSlug(slug string) bool {
	return validSlug.MatchString(slug) && !reservedProjectSlug(slug)
}

var projectSeparators = regexp.MustCompile(`[^a-z0-9]+`)

// The grouping lock keeps these names stable until the write commits.
func projectSlugs(ctx context.Context, tx *sqlx.Tx, tenant string) ([]string, error) {
	var slugs []string
	err := tx.SelectContext(ctx, &slugs, `SELECT slug FROM hosting_projects WHERE tenant_id=$1 LIMIT $2`, tenant, projectLimit)
	return slugs, err
}

func availableProjectSlug(name string, taken []string) string {
	base := strings.Trim(projectSeparators.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if base == "" {
		base = "project"
	} else if len(base) < 2 || base[0] < 'a' {
		base = "project-" + base
	}
	base = strings.TrimRight(base[:min(len(base), 48)], "-")
	slug := base
	for n := 2; reservedProjectSlug(slug) || slices.Contains(taken, slug); n++ {
		suffix := "-" + strconv.Itoa(n)
		slug = strings.TrimRight(base[:min(len(base), 48-len(suffix))], "-") + suffix
	}
	return slug
}
