package toolbox

import "regexp"

// These methods only exist on per-VM vsock. They must never be routed
// through the guest HTTP API or a user-supplied path.
const (
	MethodInstallReleaseEnvironment = "install_release_environment"
	MethodReleaseLink               = "release_link"
	ReleaseDirectory                = "/run/evs-releases/"
	MaxEnvironmentFile              = 144 << 10 // 64 KiB of values, escaped and quoted
	MaxLinkConfig                   = 2048
)

var releaseID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func ValidReleaseID(id string) bool { return releaseID.MatchString(id) }

type InstallReleaseEnvironmentRequest struct {
	ReleaseID   string `json:"release_id"`
	Environment []byte `json:"environment"`
}

type ReleaseLinkRequest struct {
	ReleaseID   string `json:"release_id"`
	GuestConfig []byte `json:"guest_config"`
}
