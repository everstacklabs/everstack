package v1

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
)

const usagePageSize = 100

var errUsageChanged = errors.New("hosting usage changed")

func usageRevision(value any) (string, error) {
	hash := sha256.New()
	if err := json.NewEncoder(hash).Encode(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Cursors are consistency checks, never credentials or SQL arguments. Bind
// the last visible key to the verified reader, effective rights, filters and
// visible revision. Every gateway can rederive it from a new authorized read.
func usageCursor(req usageRequest, d entryaccess.Decision, access projects.Permissions, revision, boundary string) string {
	scope, _ := usageRevision([]any{"hosting-usage-v1", d.InstanceID, d.OrgID, d.UserID, d.PlatformUserID,
		d.MembershipID, d.WorkspaceID, d.Role, d.Perms.Sorted(), access, req.query, revision, boundary})
	return revision + "." + boundary + "." + scope
}

func usageBoundary(row usage.Detail) string {
	key, _ := usageRevision([]string{row.EnvironmentID, row.ComponentID, row.Metric, row.Dimension, row.UsageMonth, row.Kind})
	return key
}

func validUsageCursor(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if len(part) != sha256.Size*2 {
			return false
		}
		if _, err := hex.DecodeString(part); err != nil {
			return false
		}
	}
	return true
}

func pageUsage(project *usage.Project, req usageRequest, d entryaccess.Decision, access projects.Permissions) error {
	revision, err := usageRevision(project)
	if err != nil {
		return err
	}
	project.Revision = revision
	if req.totalsOnly {
		project.Rows = []usage.Detail{}
		return nil
	}
	start := 0
	if req.after != "" {
		parts := strings.Split(req.after, ".")
		if len(parts) != 3 || req.after != usageCursor(req, d, access, parts[0], parts[1]) {
			return projects.ErrInvalid
		}
		if parts[0] != revision {
			return errUsageChanged
		}
		// Boundaries can occur only at complete, non-final pages. No
		// position supplied by the client can skip the visibility check.
		for i := usagePageSize; i < len(project.Rows); i += usagePageSize {
			if usageBoundary(project.Rows[i-1]) == parts[1] {
				start = i
				break
			}
		}
		if start == 0 {
			return projects.ErrInvalid
		}
	}
	end := min(start+usagePageSize, len(project.Rows))
	if end < len(project.Rows) {
		next := usageCursor(req, d, access, revision, usageBoundary(project.Rows[end-1]))
		project.Next = &next
	}
	project.Rows = project.Rows[start:end]
	return nil
}
