package serve

import (
	"os"
	"strings"
	"testing"
)

// A sandbox run can only settle once the manager has its database. Boot
// recovery, workspace maintenance, the reaper and the health sweeper all
// start after that, so the ledger must already listen when SetDB runs or a
// run settled during boot is lost without a gap.
func TestHostingUsageListensBeforeSandboxSettlements(t *testing.T) {
	raw, err := os.ReadFile("start_api.go")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Join(strings.Fields(string(raw)), " ")
	at := func(code string) int {
		t.Helper()
		i := strings.Index(source, code)
		if i < 0 {
			t.Fatalf("start_api.go no longer contains %q", code)
		}
		if strings.Count(source, code) != 1 {
			t.Fatalf("start_api.go contains %q more than once", code)
		}
		return i
	}
	manager := at("sandboxMgr := initSandboxManager(sandboxCfg, managedGateway)")
	listen := at("usageLedger := listenHostingUsage(sandboxMgr, agentsDB, usageInstances)")
	for _, settles := range []string{"sandboxMgr.SetDB(agentsDB)", "sandboxMgr.StartRecovery(ctx)", "sandboxMgr.StartWorkspaceMaintenance(ctx)",
		"sandboxlc.NewHealthSweeper(agentsDB, repo, sandboxMgr)"} {
		if i := at(settles); i < listen {
			t.Errorf("%s runs before the Hosting usage ledger listens", settles)
		}
	}
	if listen < manager {
		t.Error("the Hosting usage ledger must listen on the manager that settles runs")
	}
	if install := at("installHostingUsage(ctx, agentsServer, appService, usageLedger,"); install < listen {
		t.Error("installHostingUsage must attach to the ledger that already listens")
	}
}
