package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/singleflight"
)

const (
	repoSearchPageSize  = 100
	repoSearchMaxRepos  = 5000
	repoSearchCacheSize = 8
	repoSearchTTL       = 30 * time.Second
)

var (
	ErrRepositorySearchLimit = errors.New("installation exceeds the repository search limit of 5000 repositories")
	ErrRepositorySearchPage  = errors.New("invalid repository search query or pagination")
)

type repositorySearchCache struct {
	mu       sync.Mutex
	entries  map[string]repositorySearchEntry
	requests singleflight.Group
}
type repositorySearchEntry struct {
	expires time.Time
	repos   []Repository
}

// ListRepositories searches only the installation repository inventory.
// Callers must verify current installation ownership before calling.
func (s *Store) ListRepositories(ctx context.Context, app *App, tenant string, installationID int64, page, perPage int, query string) ([]Repository, int, error) {
	if page == 0 {
		page = 1
	}
	if perPage == 0 {
		perPage = 30
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if page < 1 || page > 1000000 || perPage < 1 || perPage > repoSearchPageSize || len(query) > 256 {
		return nil, 0, ErrRepositorySearchPage
	}
	if query == "" {
		return app.listRepositories(ctx, installationID, page, perPage)
	}
	key := fmt.Sprintf("%d/%d/%s", app.AppID(), installationID, tenant)
	repos, err := s.repositoryCache.get(ctx, key, app, installationID)
	if err != nil {
		return nil, 0, err
	}
	start := (page - 1) * perPage
	matches := make([]Repository, 0, perPage)
	total := 0
	for _, repo := range repos {
		if !strings.Contains(strings.ToLower(repo.FullName), query) && !strings.Contains(strings.ToLower(repo.Name), query) {
			continue
		}
		if total >= start && len(matches) < perPage {
			matches = append(matches, repo)
		}
		total++
	}
	return matches, total, nil
}

func (c *repositorySearchCache) get(ctx context.Context, key string, app *App, installationID int64) ([]Repository, error) {
	result := c.requests.DoChan(key, func() (any, error) {
		c.mu.Lock()
		cached := c.entries[key]
		c.mu.Unlock()
		if time.Now().Before(cached.expires) {
			return cached.repos, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		var repos []Repository
		for page := 1; page <= repoSearchMaxRepos/repoSearchPageSize; page++ {
			batch, total, err := app.listRepositories(fetchCtx, installationID, page, repoSearchPageSize)
			if err != nil {
				return nil, err
			}
			if total > repoSearchMaxRepos {
				return nil, ErrRepositorySearchLimit
			}
			repos = append(repos, batch...)
			if len(batch) < repoSearchPageSize || page*repoSearchPageSize >= total {
				break
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.entries == nil {
			c.entries = make(map[string]repositorySearchEntry)
		}
		if len(c.entries) >= repoSearchCacheSize {
			oldest := key
			expiry := time.Now().Add(repoSearchTTL)
			for id, entry := range c.entries {
				if entry.expires.Before(expiry) {
					expiry, oldest = entry.expires, id
				}
			}
			delete(c.entries, oldest)
		}
		c.entries[key] = repositorySearchEntry{expires: time.Now().Add(repoSearchTTL), repos: slices.Clip(repos)}
		return repos, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case value := <-result:
		if value.Err != nil {
			return nil, value.Err
		}
		return value.Val.([]Repository), nil
	}
}

// Do not retain unbounded upstream text or a reflected installation token in
// the repository picker or its cache. CloneURL is unused by this listing.
func (r *Repository) boundListFields(token string) {
	bound := func(text string, limit int) string {
		if token != "" {
			text = strings.ReplaceAll(text, token, "[REDACTED]")
		}
		if len(text) <= limit {
			return text
		}
		for !utf8.RuneStart(text[limit]) {
			limit--
		}
		return strings.Clone(text[:limit])
	}
	r.Name = bound(r.Name, 256)
	r.FullName = bound(r.FullName, 512)
	r.Description = bound(r.Description, 1024)
	r.DefaultBranch = bound(r.DefaultBranch, 256)
	r.Language = bound(r.Language, 128)
	r.HTMLURL = bound(r.HTMLURL, 1024)
	r.CloneURL = ""
}
