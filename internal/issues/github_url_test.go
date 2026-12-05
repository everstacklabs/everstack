package issues

import "testing"

func TestParseGitHubURL(t *testing.T) {
	good := []struct {
		in    string
		owner string
		repo  string
		kind  string
		n     int
	}{
		{"https://github.com/acme/api/issues/12", "acme", "api", GitHubKindIssue, 12},
		{"https://github.com/acme/api/pull/7", "acme", "api", GitHubKindPullRequest, 7},
		{"  https://github.com/acme/api/issues/12/\n", "acme", "api", GitHubKindIssue, 12},
		{"https://GitHub.com/Acme-Co/web.site_v2/issues/1", "Acme-Co", "web.site_v2", GitHubKindIssue, 1},
		{"https://github.com/acme/api/issues/2147483647", "acme", "api", GitHubKindIssue, 2147483647},
	}
	for _, g := range good {
		ref, err := ParseGitHubURL(g.in)
		if err != nil {
			t.Fatalf("%q: %v", g.in, err)
		}
		if ref.Owner != g.owner || ref.Repo != g.repo || ref.Kind != g.kind || ref.Number != g.n {
			t.Fatalf("%q: %+v", g.in, ref)
		}
	}
	if got := (GitHubRef{Owner: "acme", Repo: "api", Kind: GitHubKindPullRequest, Number: 7}).URL(); got != "https://github.com/acme/api/pull/7" {
		t.Fatalf("canonical %s", got)
	}

	bad := []string{
		"",
		"github.com/acme/api/issues/1",
		"http://github.com/acme/api/issues/1",
		"https://gitlab.com/acme/api/issues/1",
		"https://github.com.evil.com/acme/api/issues/1",
		"https://evil.com/github.com/acme/api/issues/1",
		"https://www.github.com/acme/api/issues/1",
		"https://api.github.com/repos/acme/api/issues/1",
		"https://github.com:443/acme/api/issues/1",
		"https://user@github.com/acme/api/issues/1",
		"https://user:pass@github.com/acme/api/issues/1",
		"https://github.com@evil.com/acme/api/issues/1",
		"https://github.com/acme%2Fapi/issues/1",
		"https://github.com/acme/api%2Fissues/1",
		"https://github.com/acme/api/issues%2F1",
		"https://github.com/acme/api/issues/1?x=1",
		"https://github.com/acme/api/issues/1#issuecomment-5",
		"https://github.com/acme/api/issues/1#",
		"https://github.com/acme/api/issues/1?",
		`https://github.com\acme/api/issues/1`,
		"https://github.com/acme/api/issues/ 1",
		"https://github.com/acme/api/issues/1 https://evil.com",
		"https://github.com/acme/api/pulls/1",
		"https://github.com/acme/api/issue/1",
		"https://github.com/acme/api/discussions/1",
		"https://github.com/acme/api/issues",
		"https://github.com/acme/api/issues/",
		"https://github.com/acme/api/issues/1/comments",
		"https://github.com/acme/api/issues//1",
		"https://github.com//api/issues/1",
		"https://github.com/acme//issues/1",
		"https://github.com/../api/issues/1",
		"https://github.com/acme/../issues/1",
		"https://github.com/acme/./issues/1",
		"https://github.com/-acme/api/issues/1",
		"https://github.com/acme/api/issues/abc",
		"https://github.com/acme/api/issues/1e3",
		"https://github.com/acme/api/issues/0x1F",
		"https://github.com/acme/api/issues/-1",
		"https://github.com/acme/api/issues/0",
		"https://github.com/acme/api/issues/007",
		"https://github.com/acme/api/issues/2147483648",
		"https://github.com/acme/api/issues/99999999999999999999",
		"https://github.com/acme/api/issues/１２",
		"https://github.com/ａcme/api/issues/1",
		"https://github.com/acme/api/issues/1\x00",
		"javascript:alert(1)//https://github.com/acme/api/issues/1",
		"https://github.com/" + string(make([]byte, 300)),
	}
	for _, b := range bad {
		if ref, err := ParseGitHubURL(b); err == nil {
			t.Fatalf("%q accepted as %+v", b, ref)
		}
	}
}
