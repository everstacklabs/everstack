package build

import "testing"

func TestReleaseVersionUsesOnlyLinkerInjectedVersion(t *testing.T) {
	originalVersion := version
	originalLinkedVersion := linkedVersion
	t.Cleanup(func() {
		version = originalVersion
		linkedVersion = originalLinkedVersion
	})

	t.Setenv("EVS_VERSION", "v9.9.9")
	version = ""
	linkedVersion = ""
	if got := Version(); got != "v9.9.9" {
		t.Fatalf("Version() = %q", got)
	}
	if got, ok := ReleaseVersion(); ok || got != "" {
		t.Fatalf("ReleaseVersion() = %q, %t after environment fallback", got, ok)
	}

	version = "cached-development-version"
	linkedVersion = "v1.2.3"
	if got, ok := ReleaseVersion(); !ok || got != "v1.2.3" {
		t.Fatalf("ReleaseVersion() = %q, %t", got, ok)
	}
}

func TestReleaseVersionRejectsNonReleaseLinkerValues(t *testing.T) {
	original := linkedVersion
	t.Cleanup(func() { linkedVersion = original })

	for _, value := range []string{"", "1.2.3", "v1.2", "v1.2.3-rc.1", "development"} {
		linkedVersion = value
		if got, ok := ReleaseVersion(); ok || got != value {
			t.Fatalf("ReleaseVersion() = %q, %t for %q", got, ok, value)
		}
	}
}
