package tenantstatus

import (
	"errors"
	"slices"
	"strings"
)

// ReadAddressRoutes supplies the tenant rows and their retained labels in one
// database snapshot. During a rolling upgrade an older schema has no aliases.
func ReadAddressRoutes(read func(source string) error) error {
	return readAddressRoutes(false, read)
}

// ReadAddressByLabel restricts the scan to the owner of the reserved label
// passed as SQL parameter $1 before retrieving aliases.
func ReadAddressByLabel(read func(source string) error) error {
	return readAddressRoutes(true, read)
}

func readAddressRoutes(byLabel bool, read func(source string) error) error {
	source := `SELECT tc.*, ARRAY(SELECT l.label FROM everstack.instance_host_labels l
        WHERE l.instance_id=tc.instance_id AND l.retired ORDER BY l.label) AS host_aliases
        FROM everstack.tenant_config AS tc JOIN everstack.managed_instances mi
        ON mi.id=tc.instance_id AND mi.organization_id=tc.organization_id AND mi.workspace_id=tc.workspace_id
        WHERE mi.deleted_at IS NULL`
	if byLabel {
		source += ` AND tc.instance_id=(SELECT instance_id FROM everstack.instance_host_labels WHERE label=$1)`
	}
	err := read("(" + source + ") AS tc")
	var state interface{ SQLState() string }
	if errors.As(err, &state) && state.SQLState() == "42P01" && strings.Contains(err.Error(), "instance_host_labels") {
		return read(`(SELECT tc.*, ARRAY[]::text[] AS host_aliases FROM everstack.tenant_config AS tc) AS tc`)
	}
	return err
}

// HostMatchesInstance verifies the entire address, including the region. Only
// a canonical label can use the legacy empty-URL fallback.
func HostMatchesInstance(host, gatewayURL string, aliases []string) bool {
	normalized := NormalizeHost(host)
	label, domain, dotted := strings.Cut(normalized, ".")
	if !slices.Contains(aliases, label) {
		return HostMatchesCanonical(host, gatewayURL)
	}
	_, region, valid := strings.Cut(CanonicalHost(gatewayURL), ".")
	return dotted && valid && domain != "" && domain == region
}
