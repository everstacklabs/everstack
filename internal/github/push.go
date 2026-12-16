package github

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"
)

// PushRef contains no credential. Names and event SHAs never identify a source.
type PushRef struct {
	TenantKey                           string
	AppID, InstallationID, RepositoryID int64
	Branch                              string
}

type PushLookup struct {
	Instance, Organization string
	Ref                    PushRef
	PrivateAllowed         bool
	// Admission adds an anonymous public check before queuing a release.
	Admission bool
	// ServingCommit is required when approving a previously deployed source.
	ServingCommit string
}

type PushHead struct {
	Ref           PushRef
	FullName, SHA string
	Missing       bool
	// Access stays on the gateway. A public-only plan never receives it.
	Access *RepositoryAccess `json:"-"`
}

var (
	ErrPushBinding = errors.New("GitHub App or repository binding unavailable")
	ErrPushPrivate = errors.New("private repository deployment unavailable")
	pushSHA        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	pushName       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*/[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
)

// A hook is only a hint. Its caller has already verified the exact App secret.
func (h *WebhookHandler) notifyPush(ctx context.Context, tenant string, appID int64, delivery string, body []byte) {
	var event struct {
		Ref          string `json:"ref"`
		Installation struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository struct {
			ID int64 `json:"id"`
		} `json:"repository"`
	}
	if json.Unmarshal(body, &event) != nil || tenant == "" || appID <= 0 || event.Repository.ID <= 0 || event.Installation.ID <= 0 {
		return
	}
	branch, ok := strings.CutPrefix(event.Ref, "refs/heads/")
	if !ok || !ValidPushBranch(branch) {
		return
	}
	// Do not persist arbitrary header values in application activity.
	if id, err := uuid.Parse(delivery); err != nil {
		delivery = ""
	} else {
		delivery = id.String()
	}
	h.OnPush(ctx, PushRef{tenant, appID, event.Installation.ID, event.Repository.ID, branch}, delivery)
}

func ValidPushBranch(branch string) bool {
	if branch == "" || len(branch) > 255 || branch == "@" || strings.HasPrefix(branch, "-") ||
		strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") ||
		strings.ContainsAny(branch, " ~^:?*[\\") {
		return false
	}
	for _, c := range branch {
		if c < 32 || c == 127 {
			return false
		}
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// A missing binding needs review. A failed lookup must block this attempt
// without describing it as a transfer or disclosing a database diagnostic.
func pushLookupError(err error) error {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrInstallationNotFound) || errors.Is(err, ErrGitHubAppNotFound) {
		return ErrPushBinding
	}
	return ErrRepositoryAccess
}

// OpenPushRepository accepts only a managed App. At enable, the server resolves
// the installation key within this instance and its verified organization.
// Every later call requires that exact pair, including after app replacement.
func (s *Store) OpenPushRepository(ctx context.Context, q PushLookup) (PushHead, error) {
	ref := q.Ref
	if s == nil || s.db == nil || q.Instance == "" || q.Organization == "" ||
		ref.InstallationID <= 0 || ref.RepositoryID <= 0 || !ValidPushBranch(ref.Branch) ||
		(q.ServingCommit != "" && !pushSHA.MatchString(q.ServingCommit)) {
		return PushHead{}, ErrPushBinding
	}
	if ref.TenantKey == "" && ref.AppID == 0 && q.ServingCommit != "" {
		err := s.db.QueryRowxContext(ctx, `SELECT tenant_id, app_id FROM github_app_installations
 WHERE installation_id=$1 AND tenant_id IN ($2,$3) AND status='active'`, ref.InstallationID, q.Instance, q.Organization).Scan(&ref.TenantKey, &ref.AppID)
		if err != nil {
			return PushHead{}, pushLookupError(err)
		}
	}
	if ref.AppID <= 0 || (ref.TenantKey != q.Instance && ref.TenantKey != q.Organization) {
		return PushHead{}, ErrPushBinding
	}
	installation, err := s.GetInstallationForTenant(ctx, ref.TenantKey, ref.InstallationID)
	if err != nil {
		return PushHead{}, pushLookupError(err)
	}
	if installation.AppID != ref.AppID {
		return PushHead{}, ErrPushBinding
	}
	rec, err := s.GetAppForTenantAppID(ctx, ref.TenantKey, ref.AppID)
	if err != nil {
		return PushHead{}, pushLookupError(err)
	}
	if rec.WebhookKey == "" {
		return PushHead{}, ErrPushBinding
	}
	app, err := s.BuildAppClient(rec)
	if err != nil {
		return PushHead{}, ErrRepositoryAccess
	}
	q.Ref = ref
	head, err := app.pushHead(ctx, q)
	if err == nil && q.Admission && !q.PrivateAllowed && !head.Missing {
		if err := s.pushPublic.confirm(ctx, app, q, head.FullName); err != nil {
			return PushHead{}, err
		}
	}
	return head, err
}

// Only cache positive anonymous confirmations. Every lookup still requires
// fresh installation, repository ID, visibility and branch checks. A retry
// or a second app on the same source need not spend the shared IP quota.
type pushPublicCache struct {
	once     sync.Once
	until    *lru.Cache[string, time.Time]
	requests singleflight.Group
}

func (c *pushPublicCache) confirm(ctx context.Context, app *App, q PushLookup, name string) error {
	c.once.Do(func() { c.until, _ = lru.New[string, time.Time](1024) })
	ref := q.Ref
	key := fmt.Sprintf("%q/%q/%q/%d/%d/%d/%q/%q", q.Instance, q.Organization, ref.TenantKey,
		ref.AppID, ref.InstallationID, ref.RepositoryID, ref.Branch, name)
	_, err, _ := c.requests.Do(key, func() (any, error) {
		if until, ok := c.until.Get(key); ok && time.Now().Before(until) {
			return nil, nil
		}
		owner, repo, _ := strings.Cut(name, "/")
		public, err := app.PublicRepository(ctx, owner, repo)
		if errors.Is(err, ErrRepositoryNotPublic) {
			return nil, ErrPushPrivate
		}
		if err != nil {
			return nil, ErrRepositoryAccess
		}
		if public.ID != ref.RepositoryID {
			return nil, ErrPushBinding
		}
		c.until.Add(key, time.Now().Add(10*time.Minute))
		return nil, nil
	})
	return err
}

// Mint a fresh single-repository token even if our local installation looks
// active. A stale lifecycle event cannot confer access after a transfer.
func (a *App) pushToken(ctx context.Context, ref PushRef, contents bool) (*RepositoryAccess, error) {
	signed, err := a.generateJWT()
	if err != nil {
		return nil, ErrRepositoryAccess
	}
	permissions := map[string]string{"metadata": "read"}
	if contents {
		permissions["contents"] = "read"
	}
	body, err := json.Marshal(map[string]any{"repository_ids": []int64{ref.RepositoryID}, "permissions": permissions})
	if err != nil {
		return nil, ErrRepositoryAccess
	}
	var grant struct {
		Token        string            `json:"token"`
		Expires      time.Time         `json:"expires_at"`
		Permissions  map[string]string `json:"permissions"`
		Repositories []Repository      `json:"repositories"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", ref.InstallationID)
	if err = a.repositoryRequest(ctx, http.MethodPost, path, signed, body, http.StatusCreated, &grant); err != nil {
		return nil, err
	}
	access := &RepositoryAccess{app: a, token: grant.Token}
	if grant.Token == "" || !grant.Expires.After(time.Now()) || len(grant.Repositories) != 1 ||
		grant.Repositories[0].ID != ref.RepositoryID || !pushName.MatchString(grant.Repositories[0].FullName) ||
		(contents && grant.Permissions["contents"] != "read") || (!contents && grant.Permissions["metadata"] != "read") {
		access.Close(ctx)
		return nil, ErrPushBinding
	}
	for k, v := range grant.Permissions {
		if permissions[k] != "read" || v != "read" {
			access.Close(ctx)
			return nil, ErrPushBinding
		}
	}
	access.repo = grant.Repositories[0]
	access.pinnedID = ref.RepositoryID
	return access, nil
}

// Verify visibility with a metadata-only credential before asking GitHub
// for contents access. A missing private field cannot prove public access.
func (a *App) checkPushVisibility(ctx context.Context, ref PushRef) error {
	meta, err := a.pushToken(ctx, ref, false)
	if err != nil {
		return err
	}
	defer meta.Close(ctx)
	var repo struct {
		ID         int64  `json:"id"`
		Name       string `json:"full_name"`
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	path := fmt.Sprintf("/repositories/%d", ref.RepositoryID)
	if err := a.repositoryRequest(ctx, http.MethodGet, path, meta.token, nil, http.StatusOK, &repo); err != nil {
		return err
	}
	if repo.ID != ref.RepositoryID || repo.Name != meta.RepositoryName() {
		return ErrPushBinding
	}
	if repo.Private == nil {
		return ErrRepositoryAccess
	}
	if meta.repo.Private || *repo.Private || (repo.Visibility != "" && repo.Visibility != "public") {
		return ErrPushPrivate
	}
	return nil
}

func (a *App) pushHead(ctx context.Context, q PushLookup) (PushHead, error) {
	if !q.PrivateAllowed {
		if err := a.checkPushVisibility(ctx, q.Ref); err != nil {
			return PushHead{}, err
		}
	}
	access, err := a.pushToken(ctx, q.Ref, true)
	if err != nil {
		return PushHead{}, err
	}
	keep := false
	defer func() {
		if !keep {
			access.Close(ctx)
		}
	}()
	if access.repo.Private && !q.PrivateAllowed {
		return PushHead{}, ErrPushPrivate
	}
	// Resolve the opaque node ID with the scoped credential. Require positive
	// evidence that the installation currently lists exactly the approved ID.
	var listing struct {
		Count        int `json:"total_count"`
		Repositories []struct {
			ID      int64  `json:"id"`
			Node    string `json:"node_id"`
			Name    string `json:"full_name"`
			Private *bool  `json:"private"`
		} `json:"repositories"`
	}
	if err = a.repositoryRequest(ctx, http.MethodGet, "/installation/repositories?per_page=2", access.token, nil, http.StatusOK, &listing); err != nil {
		return PushHead{}, err
	}
	if listing.Count != 1 || len(listing.Repositories) != 1 {
		return PushHead{}, ErrPushBinding
	}
	repo := listing.Repositories[0]
	if repo.ID != q.Ref.RepositoryID || repo.Node == "" || repo.Name != access.RepositoryName() || repo.Private == nil {
		return PushHead{}, ErrPushBinding
	}
	if *repo.Private && !q.PrivateAllowed {
		return PushHead{}, ErrPushPrivate
	}
	head, err := access.branchHead(ctx, q, repo.Node)
	if err != nil {
		return PushHead{}, err
	}
	if q.PrivateAllowed && (!head.Missing || q.ServingCommit != "") {
		head.Access = access
		keep = true
	}
	return head, nil
}

func (r *RepositoryAccess) branchHead(ctx context.Context, q PushLookup, node string) (PushHead, error) {
	vars := map[string]any{"id": node, "ref": "refs/heads/" + q.Ref.Branch}
	params, check := "", ""
	if q.ServingCommit != "" {
		params = ", $sha: GitObjectID!"
		check = "serving: object(oid: $sha) { __typename oid }"
		vars["sha"] = q.ServingCommit
	}
	query := `query HostingTip($id: ID!, $ref: String!` + params + `) {
 node(id:$id) { ... on Repository {
 id nameWithOwner visibility ` + check + `
 ref(qualifiedName:$ref) { prefix name target { __typename oid } }
 } } }`
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return PushHead{}, ErrRepositoryAccess
	}
	type object struct {
		Type string `json:"__typename"`
		OID  string `json:"oid"`
	}
	var result struct {
		Errors []json.RawMessage `json:"errors"`
		Data   struct {
			Node struct {
				ID, NameWithOwner, Visibility string
				Serving                       object
				Ref                           json.RawMessage
			}
		}
	}
	if err = r.app.repositoryRequest(ctx, http.MethodPost, "/graphql", r.token, body, http.StatusOK, &result); err != nil {
		return PushHead{}, err
	}
	n := result.Data.Node
	if len(result.Errors) > 0 || n.ID != node || n.NameWithOwner != r.repo.FullName || len(n.Ref) == 0 ||
		(n.Visibility != "PUBLIC" && n.Visibility != "PRIVATE" && n.Visibility != "INTERNAL") {
		return PushHead{}, ErrRepositoryAccess
	}
	if n.Visibility != "PUBLIC" && !q.PrivateAllowed {
		return PushHead{}, ErrPushPrivate
	}
	if q.ServingCommit != "" && (n.Serving.Type != "Commit" || n.Serving.OID != q.ServingCommit) {
		return PushHead{}, ErrPushBinding
	}
	head := PushHead{Ref: q.Ref, FullName: n.NameWithOwner}
	if string(n.Ref) == "null" {
		head.Missing = true
		return head, nil
	}
	var ref struct {
		Prefix, Name string
		Target       object
	}
	if json.Unmarshal(n.Ref, &ref) != nil || ref.Prefix != "refs/heads/" || ref.Name != q.Ref.Branch ||
		ref.Target.Type != "Commit" || !pushSHA.MatchString(ref.Target.OID) {
		return PushHead{}, ErrRepositoryAccess
	}
	head.SHA = ref.Target.OID
	return head, nil
}
