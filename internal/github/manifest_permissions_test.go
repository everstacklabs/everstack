package github

import (
	"slices"
	"testing"
)

// New Apps request issue access and the issue and pull request events. The
// existing permissions stay: agents read code and open pull requests.
func TestManifestRequestsIssueAccess(t *testing.T) {
	p := manifestPermissions()
	want := map[string]string{"contents": "read", "metadata": "read", "pull_requests": "write", "issues": "write"}
	for k, v := range want {
		if p[k] != v {
			t.Fatalf("permission %s = %q, want %q (all: %v)", k, p[k], v, p)
		}
	}
	if len(p) != len(want) {
		t.Fatalf("unexpected permissions %v", p)
	}
	ev := manifestEvents()
	for _, e := range []string{"push", "issues", "pull_request"} {
		if !slices.Contains(ev, e) {
			t.Fatalf("events %v lack %s", ev, e)
		}
	}
}
