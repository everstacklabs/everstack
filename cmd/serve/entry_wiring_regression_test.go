package serve

import (
	"os"
	"strings"
	"testing"
)

// Startup wiring is covered here because a unit handler with a correctly
// supplied pool cannot catch an omitted pool in the standalone process.
func TestSSHProxyProcessEntryWiring(t *testing.T) {
	source, err := os.ReadFile("ssh_proxy.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"AuthorizationDB: entryDB", "enterprise.SetManagedGateway(isManagedGateway(sharedMode))", "entryaccess.LogMode()"} {
		// Ignore gofmt's alignment of composite-literal fields.
		compact := strings.Join(strings.Fields(string(source)), " ")
		if !strings.Contains(compact, required) {
			t.Errorf("standalone SSH startup missing %s", required)
		}
	}
}
func TestCLIMembershipPoolRetainsPrimaryFallback(t *testing.T) {
	source, err := os.ReadFile("start_api.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"cliServer.SetAuthorizationDB(cookieSessionAuthDB)", "cliServer.SetEntryAuthorizationDB(retentionPolicyDB)", "cookieSessionAuthDB = initRes.Primary.RW"} {
		if !strings.Contains(string(source), required) {
			t.Errorf("missing independent credential/policy wiring: %s", required)
		}
	}
}
