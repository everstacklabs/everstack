package tenantlive

import (
	"testing"
	"time"
)

func TestModerationHookDefaultsToNothingRefused(t *testing.T) {
	SetModerationCheck(nil)
	if Moderated("inst", "key", "user") {
		t.Fatal("without a check installed (self-hosted) nothing is refused")
	}
	SetModerationCheck(func(tenantID, keyID, userID string) bool { return userID == "banned" })
	t.Cleanup(func() { SetModerationCheck(nil) })
	if !Moderated("", "", "banned") || Moderated("", "", "other") {
		t.Fatal("installed check not consulted")
	}
}

// Never loaded refuses nothing: with the platform database down at boot,
// refusing every key would take every tenant offline.
func TestModerationSnapshotNeverLoadedRefusesNothing(t *testing.T) {
	m := NewModerationSnapshot(nil, nil)
	if m.Loaded() || m.Refused("inst", "key", "user") || m.Refused("", "", "") {
		t.Fatal("an unloaded snapshot refused a key")
	}
}

func TestModerationSnapshotMatches(t *testing.T) {
	m := NewModerationSnapshot(nil, nil)
	m.state.Store(&moderationState{
		tenants:  setOf(cleanIDs([]string{"AAAAAAAA-0000-4000-8000-000000000001", " ", ""})),
		keys:     setOf(cleanIDs([]string{"key-banned"})),
		users:    setOf(cleanIDs([]string{"Ba-MixedCase", ""})),
		loadedAt: time.Now(),
	})
	for _, tc := range []struct {
		tenant, key, user string
		want              bool
	}{
		{"aaaaaaaa-0000-4000-8000-000000000001", "", "", true},
		{" AAAAAAAA-0000-4000-8000-000000000001 ", "", "", true},
		{"", "key-banned", "", true},
		{"", "", "Ba-MixedCase", true},
		{"other", "other", "other", false},
		// A blank never matches, even though blanks were in the input.
		{"", "", "", false},
		{" ", " ", " ", false},
	} {
		if got := m.Refused(tc.tenant, tc.key, tc.user); got != tc.want {
			t.Errorf("Refused(%q, %q, %q) = %v, want %v", tc.tenant, tc.key, tc.user, got, tc.want)
		}
	}
}

func TestCleanIDsKeepsCaseAndDropsBlanks(t *testing.T) {
	got := cleanIDs([]string{" b ", "", "A", "b", "  "})
	if len(got) != 2 || got[0] != "A" || got[1] != "b" {
		t.Fatalf("cleanIDs = %q", got)
	}
}
