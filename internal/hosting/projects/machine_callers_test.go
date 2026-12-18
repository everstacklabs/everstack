package projects

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const modulePrefix = "github.com/everstacklabs/everstack/"

type sourcePackage struct {
	ImportPath, Dir, Export string
	GoFiles, CgoFiles       []string
}

// A transport inventory cannot see an MCP tool or an adapter calling a
// service in-process. Use method selections, including method values, so
// aliases, embedded managers and narrow interfaces are covered too.
func TestReviewedMachineCallers(t *testing.T) {
	got := map[string][]string{}
	scanned := map[string]bool{}
	// Both trees must match the full inventory. The public tree contains
	// the default and CE builds and deliberately omits the enterprise code.
	variants := []string{"", "enterprise"}
	marker, err := os.ReadFile("../../../.github/PUBLIC_PROJECTION")
	if err == nil {
		if strings.TrimSpace(string(marker)) != "everstack-public-projection-v1" {
			t.Fatal("unrecognized public projection marker")
		}
		variants = []string{"", "ce"}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, tags := range variants {
		for site, targets := range machineCallSites(t, tags, scanned) {
			if old, ok := got[site]; ok && strings.Join(old, ",") != strings.Join(targets, ",") {
				t.Fatalf("different machine calls across build tags in %s: %v and %v", site, old, targets)
			}
			got[site] = targets
		}
	}
	for _, group := range []string{reviewedMachineAPI, reviewedMachineRuntime} {
		for _, row := range strings.Split(strings.TrimSpace(group), "\n") {
			if row == "" || strings.HasPrefix(row, "# ") {
				continue
			}
			site, want, ok := strings.Cut(row, " ")
			if !ok {
				t.Fatalf("invalid inventory row %q", row)
			}
			if found := strings.Join(got[site], ","); found != want {
				t.Errorf("review changed machine access at %s: have %q, want %q", site, found, want)
			}
			delete(got, site)
		}
	}
	for site, targets := range got {
		t.Errorf("unreviewed machine call: %s %s", site, strings.Join(targets, ","))
	}
}

func machineCallSites(t *testing.T, tags string, scanned map[string]bool) map[string][]string {
	t.Helper()
	cmd := exec.Command("go", "list", "-mod=readonly", "-p=3", "-deps", "-export", "-tags="+tags, "-json=ImportPath,Dir,Export,GoFiles,CgoFiles", "./...")
	cmd.Dir = "../../.."
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list for %q: %v: %s", tags, err, stderr.String())
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	all := map[string]sourcePackage{}
	for dec.More() {
		var p sourcePackage
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		all[p.ImportPath] = p
	}
	set := token.NewFileSet()
	imp := importer.ForCompiler(set, "gc", func(path string) (io.ReadCloser, error) { return os.Open(all[path].Export) })
	root, err := filepath.Abs(cmd.Dir)
	if err != nil {
		t.Fatal(err)
	}
	methods := machineMethods(t, imp)
	calls := map[string][]string{}
	for _, p := range all {
		if !strings.HasPrefix(p.ImportPath, modulePrefix) && p.ImportPath != strings.TrimSuffix(modulePrefix, "/") {
			continue
		}
		// Reuse identical build artifacts shared by both configurations.
		if p.Export != "" {
			if scanned[p.Export] {
				continue
			}
			scanned[p.Export] = true
		}
		var files []*ast.File
		candidate := false
		for _, name := range append(p.GoFiles, p.CgoFiles...) {
			file, err := parser.ParseFile(set, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, file)
			// Only packages using one of the guarded names need full type checking.
			if !candidate {
				ast.Inspect(file, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && methods[sel.Sel.Name] != nil {
						candidate = true
					}
					return !candidate
				})
			}
		}
		if !candidate {
			continue
		}
		c := types.Config{Importer: imp, FakeImportC: true}
		info := types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
		if _, err := c.Check(p.ImportPath, set, files, &info); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			for _, decl := range f.Decls {
				ast.Inspect(decl, func(n ast.Node) bool {
					x, ok := n.(*ast.SelectorExpr)
					if !ok || methods[x.Sel.Name] == nil {
						return true
					}
					sel := info.Selections[x]
					if sel == nil || sel.Kind() == types.FieldVal {
						return true
					}
					m, ok := sel.Obj().(*types.Func)
					if !ok {
						return true
					}
					for _, guarded := range methods[m.Name()] {
						if !guarded.matches(m) {
							continue
						}
						file := set.PositionFor(x.Pos(), false).Filename
						site, err := filepath.Rel(root, file)
						if err != nil {
							t.Fatal(err)
						}
						site = filepath.ToSlash(site) + ":" + callerName(decl)
						calls[site] = append(calls[site], guarded.label+"."+m.Name())
						break
					}
					return true
				})
			}
		}
	}
	for _, names := range calls {
		sort.Strings(names)
	}
	return calls
}

func callerName(d ast.Decl) string {
	f, ok := d.(*ast.FuncDecl)
	if !ok {
		return "init"
	}
	if f.Recv == nil {
		return f.Name.Name
	}
	return callerReceiver(f.Recv.List[0].Type) + "." + f.Name.Name
}

func callerReceiver(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return callerReceiver(e.X)
	case *ast.IndexExpr:
		return callerReceiver(e.X)
	case *ast.IndexListExpr:
		return callerReceiver(e.X)
	}
	panic("unknown receiver")
}

type machineMethod struct {
	receiver, label string
	fn              *types.Func
}

func (m machineMethod) matches(fn *types.Func) bool {
	recv := fn.Signature().Recv().Type()
	if strings.TrimPrefix(recv.String(), "*") == m.receiver {
		return true
	}
	contract, ok := recv.Underlying().(*types.Interface)
	return ok && types.Identical(m.fn.Type(), fn.Type()) && types.Implements(m.fn.Signature().Recv().Type(), contract)
}

func machineMethods(t *testing.T, imp types.Importer) map[string][]machineMethod {
	t.Helper()
	methods := map[string][]machineMethod{}
	for _, typ := range []struct{ path, name, label, reads string }{
		{"internal/sandbox", "SandboxManager", "manager", `AccruedCostForWindow ActivePortSubdomain AggregateStats AggregateStatsForTenant AutomationAllowed
 BackendName BackendStatus CanAccessMachine CheckAgentTarget CheckMachineWrite CheckpointPlacement ClampToGlobalLimits
 ClampToGlobalLimitsForTenant ClampToTrooperLimits CodingAgentKeepsAwake CollectStats ComputeUsage ConcurrencyScope
 ConcurrentSandboxCount ConcurrentSandboxLimit DB DNSServers DefaultImage DescribePending DetectListeningPorts
 EffectiveDiskRateUSD GetBySandboxID GetBySandboxIDOrName GetBySandboxIDOrNameInScope GetBySandboxIDOrNameScoped
 GetBySandboxIDOrShortCodeInScope GetBySandboxNameInScope GetExpiredInstances GetFileInfo GetInstance GetInstanceConfig
 GlobalConfig GuardDestructivePaths HasDurableWorkspace Healthy IdleSleepCandidatesSpecial InstanceComputeSnapshot
 IsBrowserHeadedEnabled IsSandboxRecoverable IsTrooperFeatureEnabled ListExposedPorts ListFiles ListFilesBySandboxID
 ListInstances ListInstancesForTenant ListShellSessions LiveAccruedCost LiveAccruedCostAll LiveAccruedCostParts LiveControlPort LogHistoryEnabled
 Logs LookupInstanceByIDFromDB LookupInstanceByIDFromDBInScope LookupInstanceByIDFromDBScoped LookupInstanceByIDOrShortCodeFromDBInScope
 LookupInstanceByNameFromDBInScope LookupInstanceBySession LookupPortMapping MachineSizes NormalizeStoredMachineProfile
 ProductionEnabled ReadFile ReadFileBySandboxID RecoveryAvailable RecoveryEnabled RecoveryEstimateTier RecoveryRepository RecoveryScope
 RecoveryTier RequireConcurrentSandboxSlot RequireSandboxBilling SearchFiles SessionUsableByTenant Stats SupportsMachineClass TenantActive
 TenantComputeSnapshot TrooperExists ValidateGitImport ValidateLinkedGitImport ValidateSandboxMachineProfile ValidateTailscaleAccess
 WorkspaceMaxBytes WorkspacePersistenceConfigured`},
		{"internal/sandbox", "InstancePorts", "ports", "ListExposedPorts DetectListeningPorts"},
		{"internal/sandbox", "PortExposer", "exposure", ""},
		{"internal/sandbox", "CodeContextManager", "code", "List Get"},
		{"internal/sandbox/controlplane", "LifecycleService", "lifecycle", ""},
		{"internal/orchestrator/sandbox", "Repository", "repo", "GetByID GetFork GetRestore GetByShortCode ListByTenant ListByTenantFiltered"},
		{"internal/sandbox", "Backend", "guest", "Name List ReadFile ListFiles Logs Status Healthy DescribePending Stats DetectListeningPorts"},
		{"internal/trooper", "Manager", "trooper", ""},
		{"internal/api/grpc/agents/v1", "Server", "rpc", ""},
	} {
		pkg, err := imp.Import(modulePrefix + typ.path)
		if err != nil {
			t.Fatal(err)
		}
		obj := pkg.Scope().Lookup(typ.name)
		if obj == nil {
			t.Fatal("missing guarded type", typ.name)
		}
		receiver := obj.Type()
		if _, ok := receiver.Underlying().(*types.Interface); !ok {
			receiver = types.NewPointer(receiver)
		}
		set := types.NewMethodSet(receiver)
		for i := 0; i < set.Len(); i++ {
			m := set.At(i).Obj().(*types.Func)
			if !m.Exported() || containsWord(typ.reads, m.Name()) {
				continue
			}
			if typ.label == "rpc" && !containsWord(machineServiceMethods, m.Name()) {
				continue
			}
			methods[m.Name()] = append(methods[m.Name()], machineMethod{modulePrefix + typ.path + "." + typ.name, typ.label, m})
		}
	}
	return methods
}

func containsWord(words, word string) bool {
	for _, s := range strings.Fields(words) {
		if s == word {
			return true
		}
	}
	return false
}

const machineServiceMethods = `CreateSandbox ExecuteSandboxCommand StopSandbox DestroySandbox TerminateSandbox ReviveSandbox
 RecreateSandbox UpdateSandboxAutoIntervals ResizeSandbox ExposePort UnexposePort ForkSandbox CaptureSandboxCheckpoint
 RestoreSandboxCheckpoint DeleteSandboxCheckpoint UpdateSandboxBackupPolicy UpdateSandboxAccess GlobalReplace SandboxLSP ComputerUse AddSSHKey
 DeleteSSHKey GrantSandboxSSHAccess RevokeSandboxSSHAccess CreateSandboxSSHToken RevokeSandboxSSHToken
 CreateCron UpdateCron DeleteCron CreateWebhook DeleteWebhook StartSandboxCodingTask ControlSandboxCodingTask
 CreateAgent UpdateAgent DeleteAgent CreateAgentRevision ProvisionAgent WakeAgent SleepAgent DeleteTrooper ProvisionTrooper
 SleepTrooper WakeTrooper CancelSession CompleteSession RunTurnStream`
