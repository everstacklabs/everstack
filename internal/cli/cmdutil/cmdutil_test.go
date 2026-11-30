package cmdutil

import (
	"errors"
	"io"
	"testing"

	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	"github.com/everstacklabs/everstack/internal/cli/output"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/spf13/cobra"
)

func TestResolveFlagEnvironmentAndLoginPrecedence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "https://environment.example")
	t.Setenv("EVS_API_KEY", "environment-key")
	t.Setenv("EVS_TENANT_ID", "environment-tenant")

	if err := clicfg.Save(&clicfg.Config{
		ActiveContext: "test",
		Contexts: map[string]clicfg.Context{
			"test": {APIURL: "https://context.example"},
		},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := credentials.Save("test", credentials.Token{APIKey: "login-key"}); err != nil {
		t.Fatalf("save credentials: %v", err)
	}

	root := newTestRoot()
	if err := root.PersistentFlags().Set("api-url", "https://flag.example/"); err != nil {
		t.Fatal(err)
	}
	if err := root.PersistentFlags().Set("api-key", "flag-key"); err != nil {
		t.Fatal(err)
	}
	if err := root.PersistentFlags().Set("tenant-id", "flag-tenant"); err != nil {
		t.Fatal(err)
	}

	got, err := Resolve(root, cliruntime.Overrides{})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.APIURL != "https://flag.example" || got.APIKey != "flag-key" || got.TenantID != "flag-tenant" {
		t.Fatalf("Resolve() = %#v, want root flag values", got)
	}

	got, err = Resolve(root, cliruntime.Overrides{APIURL: "https://local.example", APIKey: "local-key", TenantID: "local-tenant"})
	if err != nil {
		t.Fatalf("Resolve(local) error = %v", err)
	}
	if got.APIURL != "https://local.example" || got.APIKey != "local-key" || got.TenantID != "local-tenant" {
		t.Fatalf("Resolve(local) = %#v, want command-local values", got)
	}

	environmentRoot := newTestRoot()
	got, err = Resolve(environmentRoot, cliruntime.Overrides{})
	if err != nil {
		t.Fatalf("Resolve(environment) error = %v", err)
	}
	if got.APIURL != "https://environment.example" || got.APIKey != "environment-key" || got.TenantID != "environment-tenant" {
		t.Fatalf("Resolve(environment) = %#v, want environment values", got)
	}

	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")
	got, err = Resolve(newTestRoot(), cliruntime.Overrides{})
	if err != nil {
		t.Fatalf("Resolve(login) error = %v", err)
	}
	if got.APIURL != "https://context.example" || got.APIKey != "login-key" || got.ContextName != "test" {
		t.Fatalf("Resolve(login) = %#v, want active context and login", got)
	}
}

func TestPrinterOutputPrecedence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_OUTPUT", "json")
	if err := clicfg.Save(&clicfg.Config{
		ActiveContext: "test",
		Contexts: map[string]clicfg.Context{
			"test": {Output: "yaml"},
		},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	root := newTestRoot()
	printer, err := Printer(root)
	if err != nil {
		t.Fatalf("Printer() error = %v", err)
	}
	if printer.Format != output.FormatJSON {
		t.Fatalf("environment format = %q, want json", printer.Format)
	}

	if err := root.PersistentFlags().Set("output", "table"); err != nil {
		t.Fatal(err)
	}
	printer, err = Printer(root)
	if err != nil {
		t.Fatalf("Printer(flag) error = %v", err)
	}
	if printer.Format != output.FormatTable {
		t.Fatalf("flag format = %q, want table", printer.Format)
	}

	t.Setenv("EVS_OUTPUT", "")
	printer, err = Printer(newTestRoot())
	if err != nil {
		t.Fatalf("Printer(context) error = %v", err)
	}
	if printer.Format != output.FormatYAML {
		t.Fatalf("context format = %q, want yaml", printer.Format)
	}
}

func TestPrinterJSONAlias(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_OUTPUT", "yaml")
	root := newTestRoot()
	root.Flags().Bool("json", false, "output JSON")
	if err := root.Flags().Set("json", "true"); err != nil {
		t.Fatal(err)
	}

	printer, err := Printer(root)
	if err != nil {
		t.Fatalf("Printer() error = %v", err)
	}
	if printer.Format != output.FormatJSON {
		t.Fatalf("--json format = %q, want json", printer.Format)
	}
}

func TestPaginateStopsOnShortPageAndVisitor(t *testing.T) {
	var offsets []int32
	var visited []int
	err := Paginate(2, func(limit, offset int32) ([]int, error) {
		offsets = append(offsets, offset)
		if limit != 2 {
			t.Fatalf("limit = %d, want 2", limit)
		}
		return map[int32][]int{0: {1, 2}, 2: {3}}[offset], nil
	}, func(item int) bool {
		visited = append(visited, item)
		return true
	})
	if err != nil {
		t.Fatalf("Paginate() error = %v", err)
	}
	if len(offsets) != 2 || offsets[0] != 0 || offsets[1] != 2 {
		t.Fatalf("offsets = %v, want [0 2]", offsets)
	}
	if len(visited) != 3 {
		t.Fatalf("visited = %v, want three items", visited)
	}

	fetches := 0
	err = Paginate(2, func(int32, int32) ([]int, error) {
		fetches++
		return []int{1, 2}, nil
	}, func(int) bool { return false })
	if err != nil || fetches != 1 {
		t.Fatalf("visitor stop = error:%v fetches:%d, want nil and one fetch", err, fetches)
	}

	want := errors.New("page failed")
	err = Paginate(1, func(int32, int32) ([]int, error) { return nil, want }, func(int) bool { return true })
	if !errors.Is(err, want) {
		t.Fatalf("Paginate() error = %v, want %v", err, want)
	}
}

func TestConfirmHonorsYesFlag(t *testing.T) {
	root := newTestRoot()
	if err := root.PersistentFlags().Set("yes", "true"); err != nil {
		t.Fatal(err)
	}
	if !Confirm(root, "delete it?") {
		t.Fatal("Confirm() = false with --yes")
	}
}

func newTestRoot() *cobra.Command {
	root := &cobra.Command{Use: "evs"}
	root.SetOut(io.Discard)
	AddGlobalFlags(root)
	return root
}
