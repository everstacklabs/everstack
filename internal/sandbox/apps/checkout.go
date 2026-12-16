package apps

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func (s *Service) openGitHubRepository(ctx context.Context, tenant string, source Source) (*github.RepositoryAccess, error) {
	if source.InstallationID == 0 {
		return nil, nil
	}
	if s.GitHub == nil {
		return nil, github.ErrRepositoryAccess
	}
	return s.GitHub.OpenGitHubRepository(ctx, tenant, source.Repo, source.InstallationID)
}

func (s *Service) checkout(ctx context.Context, j *job, id, dir string) string {
	if err := s.recordPhase(ctx, *j, "checkout"); err != nil {
		return "Could not record checkout."
	}
	repo := j.Config.Repo
	var access *github.RepositoryAccess
	if m := j.Config.Push; m != nil {
		if !j.Pending {
			head, err := s.servingPushHead(ctx, *j)
			if err != nil {
				return "Could not verify the serving repository."
			}
			j.push.head = &head
		}
		head := j.push.head
		if head == nil || head.Ref != m.Ref || j.Commit != m.SHA || j.Config.Ref != m.SHA {
			return "Could not verify the approved release."
		}
		repo, access = head.FullName, head.Access
		j.push.head = nil
		defer access.Close(ctx)
	}
	url, err := sandbox.GitHubCloneURL(repo)
	if err != nil {
		return "Git checkout failed. Check the repository URL."
	}
	ref := j.Config.Ref
	if j.Commit != "" {
		ref = j.Commit
	}
	if j.Config.Push == nil {
		access, err = s.openGitHubRepository(ctx, j.Tenant, j.Config.Source)
		if err != nil {
			return err.Error()
		}
		defer access.Close(ctx)
	}
	var sha string
	if access != nil {
		var output func(string)
		if j.Pending && releaseLogsAllowed(ctx, j.Tenant) {
			output = func(text string) { s.captureReleaseOutput(ctx, *j, id, "checkout", text) }
		}
		sha, err = s.Runtime.CheckoutAuthenticatedGitHubRelease(ctx, j.Tenant, id, dir, url, ref, access, output)
		if errors.Is(err, sandbox.ErrGitCheckoutBusy) {
			j.push.reason = pushBusy
			return "Too many deployments are running on this gateway; try again shortly"
		}
		if errors.Is(err, sandbox.ErrHostGitCheckoutUnsupported) {
			return "Authenticated Git checkout is unsupported on this gateway platform"
		}
		if err != nil {
			j.push.reason = commandReason(err, pushCheckoutFailed)
			return "Git checkout failed. Check repository access and ref."
		}
	} else {
		req := sandbox.GitHubReleaseCheckout(dir, url, ref)
		result, err := s.Runtime.ExecBySandboxID(ctx, id, req)
		if result != nil {
			s.captureReleaseOutput(ctx, *j, id, "checkout", result.Stderr)
		}
		if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
			j.push.reason = commandReason(err, pushCheckoutFailed)
			return "Git checkout failed. Check repository access and ref."
		}
		sha = strings.TrimSpace(result.Stdout)
	}
	if !commitPattern.MatchString(sha) || (j.Commit != "" && sha != j.Commit) {
		j.push.reason = pushSHAMismatch
		return "Git checkout returned an unexpected commit."
	}
	j.Commit = sha
	s.captureReleaseOutput(ctx, *j, id, "checkout", "Checked out "+sha)
	if !j.Pending {
		return ""
	}
	var metadata github.CommitDetails
	if access != nil {
		metadata, err = access.Commit(ctx, sha)
		if err != nil {
			j.push.reason = pushGitHubUnavailable
			return "Could not read commit details from GitHub."
		}
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE sandbox_app_releases r SET commit_sha=$2,commit_message=$3,commit_author=$4
 FROM sandbox_apps a WHERE r.id=$1 AND r.state='building' AND a.pending_release=r.id AND a.lease=$5
 AND a.label=r.app_label AND a.tenant_id=$6 AND a.sandbox_id=$7`,
		j.Key, sha, commitSubject(metadata.Message), metadata.Author, j.Lease, j.Tenant, j.ID)
	if err != nil {
		return "Could not save the source revision."
	}
	if n, _ := result.RowsAffected(); n != 1 && j.Config.Push != nil {
		return "Deployment lease changed."
	}
	return ""
}

func commitSubject(message string) string {
	const maxSubjectBytes = 1024
	if newline := strings.IndexAny(message, "\r\n"); newline >= 0 {
		message = message[:newline]
	}
	if len(message) <= maxSubjectBytes {
		return message
	}
	end := maxSubjectBytes
	for !utf8.RuneStart(message[end]) {
		end--
	}
	return message[:end]
}

func (s *Service) recordPhase(ctx context.Context, j job, phase string) error {
	if !j.Pending {
		return nil
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE sandbox_app_releases r SET
 state='building',
 started_at=COALESCE(started_at,now()),
 checkout_at=COALESCE(checkout_at,CASE WHEN $3='checkout' THEN now() END),
 build_at=COALESCE(build_at,CASE WHEN $3='build' THEN now() END),
 readiness_at=COALESCE(readiness_at,CASE WHEN $3='readiness' THEN now() END)
 FROM sandbox_apps a WHERE r.id=$1 AND r.state IN ('queued','building') AND a.lease=$2 AND a.pending_release=r.id
 AND a.label=r.app_label AND a.tenant_id=$4 AND a.sandbox_id=$5`,
		j.Key, j.Lease, phase, j.Tenant, j.ID)
	if err != nil {
		return err
	}
	if changed, err := res.RowsAffected(); err != nil || changed != 1 {
		return errors.New("deployment lease changed")
	}
	return nil
}
