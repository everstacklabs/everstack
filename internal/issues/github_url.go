package issues

import (
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/github"
)

// GitHub link kinds and states, as stored.
const (
	GitHubKindIssue       = "issue"
	GitHubKindPullRequest = "pull_request"

	GitHubStateOpen   = "open"
	GitHubStateClosed = "closed"
	GitHubStateMerged = "merged"
)

// GitHubRef is a parsed GitHub issue or pull request URL.
type GitHubRef struct {
	Owner  string
	Repo   string
	Kind   string
	Number int
}

// FullName is owner/repo.
func (r GitHubRef) FullName() string { return r.Owner + "/" + r.Repo }

// URL is the canonical web URL.
func (r GitHubRef) URL() string { return GitHubItemURL(r.FullName(), r.Kind, r.Number) }

// GitHubItemURL is https://github.com/{full}/(issues|pull)/{number}.
func GitHubItemURL(fullName, kind string, number int) string {
	seg := "issues"
	if kind == GitHubKindPullRequest {
		seg = "pull"
	}
	return "https://github.com/" + fullName + "/" + seg + "/" + strconv.Itoa(number)
}

const githubWebPrefix = "https://github.com/"

// maxGitHubURL bounds a pasted URL; a real one is under 160 characters.
const maxGitHubURL = 300

var errGitHubURL = ErrInvalid{"paste the URL of a GitHub issue or pull request, like https://github.com/owner/repo/issues/123, with nothing after the number"}

// ParseGitHubURL parses https://github.com/{owner}/{repo}/(issues|pull)/{n}
// strictly, on the raw string: the scheme must be https and the host
// exactly github.com (no port, no userinfo, no other host that merely starts
// with it), with exactly those four path segments and nothing else: no
// query, fragment, percent-encoding, backslash or whitespace. Owner and repo
// must be valid GitHub names, and the number a positive 32-bit integer. A
// single trailing slash is allowed. The server never fetches the URL; it
// reads the item through the API by owner, repo and number.
func ParseGitHubURL(raw string) (GitHubRef, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxGitHubURL {
		return GitHubRef{}, errGitHubURL
	}
	for _, c := range s {
		if c <= ' ' || c >= 0x7f || strings.ContainsRune(`%?#\@`, c) {
			return GitHubRef{}, errGitHubURL
		}
	}
	if len(s) <= len(githubWebPrefix) || !strings.EqualFold(s[:len(githubWebPrefix)], githubWebPrefix) {
		return GitHubRef{}, errGitHubURL
	}
	rest := strings.TrimSuffix(s[len(githubWebPrefix):], "/")
	seg := strings.Split(rest, "/")
	if len(seg) != 4 {
		return GitHubRef{}, errGitHubURL
	}
	ref := GitHubRef{Owner: seg[0], Repo: seg[1]}
	if !github.ValidOwner(ref.Owner) || !github.ValidRepoName(ref.Repo) {
		return GitHubRef{}, errGitHubURL
	}
	switch seg[2] {
	case "issues":
		ref.Kind = GitHubKindIssue
	case "pull":
		ref.Kind = GitHubKindPullRequest
	default:
		return GitHubRef{}, errGitHubURL
	}
	n := seg[3]
	if n == "" || len(n) > 10 || n[0] == '0' {
		return GitHubRef{}, errGitHubURL
	}
	for _, c := range n {
		if c < '0' || c > '9' {
			return GitHubRef{}, errGitHubURL
		}
	}
	v, err := strconv.ParseInt(n, 10, 32)
	if err != nil || v <= 0 {
		return GitHubRef{}, errGitHubURL
	}
	ref.Number = int(v)
	return ref, nil
}
