// Package doctor implements the `evs doctor` diagnostics command.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/build"
	"github.com/everstacklabs/everstack/internal/cli/agentproject"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/everstacklabs/everstack/internal/updatecheck"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

var (
	latestVersion  = updatecheck.LatestVersion
	currentVersion = build.Version
	upgradeCommand = func() string {
		path, err := os.Executable()
		if err == nil {
			if resolved, resolveErr := filepath.EvalSymlinks(path); resolveErr == nil {
				path = resolved
			}
		}
		return updatecheck.UpgradeCommand(path)
	}
)

var errChecksFailed = errors.New("one or more doctor checks failed")

type check struct {
	Name   string `json:"name" yaml:"name"`
	Status string `json:"status" yaml:"status"`
	Detail string `json:"detail" yaml:"detail"`
	Fix    string `json:"fix,omitempty" yaml:"fix,omitempty"`
}

type report struct {
	Checks []check `json:"checks" yaml:"checks"`
	OK     bool    `json:"ok" yaml:"ok"`
}

// New creates the `evs doctor` command.
func New() *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check whether Everstack is ready to run agents", Args: cobra.NoArgs,
		SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd) },
	}
}

func run(cmd *cobra.Command) error {
	checks := make([]check, 0, 6)
	factory, session, resolveErr := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	var modelsResponse *gatewayv1.ListModelsResponse
	var modelsErr error
	if resolveErr != nil {
		// The remaining server checks need a credential. Failing each of them
		// with the same cause, and a fix for a different problem, buries the
		// one thing to do.
		checks = append(checks,
			failed("Login", resolveErr.Error(), "Run `evs login`, or set EVS_API_KEY."),
			skippedCheck("API reachability"),
		)
	} else {
		checks = append(checks, checkLogin(cmd, factory))
		response, err := factory.Gateway().ListModels(cmd.Context(), connect.NewRequest(&gatewayv1.ListModelsRequest{}))
		modelsErr = err
		if response != nil {
			modelsResponse = response.Msg
		}
		checks = append(checks, checkAPIReachability(session.APIURL, modelsErr))
	}
	checks = append(checks, checkVersion(cmd.Context()))

	var models map[string]struct{}
	if factory == nil {
		checks = append(checks, skippedCheck("Providers"), skippedCheck("Model routing"))
	} else {
		checks = append(checks, checkProviders(cmd, factory))
		modelCheck, routed := checkModels(modelsResponse, modelsErr)
		checks = append(checks, modelCheck)
		models = routed
	}
	if projectCheck := checkProject(models); projectCheck != nil {
		checks = append(checks, *projectCheck)
	}

	ok := true
	for _, item := range checks {
		if item.Status == "fail" {
			ok = false
		}
	}
	if err := print(cmd, report{Checks: checks, OK: ok}); err != nil {
		return err
	}
	if !ok {
		return errChecksFailed
	}
	return nil
}

func checkLogin(cmd *cobra.Command, factory *client.Factory) check {
	identity, err := factory.Whoami(cmd.Context())
	if errors.Is(err, client.ErrNoUserSession) {
		// An API key is a valid way to run the CLI, typically in CI. It has
		// no person behind it, which is not a failure.
		return passed("Login", "using an API key")
	}
	if err != nil {
		return failed("Login", err.Error(), "Run `evs login` again and select the intended organization.")
	}
	who := identity.Email
	if who == "" {
		who = identity.UserID
	}
	return passed("Login", "token valid for "+who)
}

func checkAPIReachability(endpoint string, err error) check {
	if err == nil {
		return passed("API reachability", endpoint)
	}
	code := connect.CodeOf(err)
	if code == connect.CodeUnauthenticated || code == connect.CodePermissionDenied {
		return passed("API reachability", endpoint+" responded")
	}
	return failed("API reachability", cmdutil.MapError(err).Error(), "Check the API URL, network access, and Everstack service health.")
}

func checkVersion(parent context.Context) check {
	current := currentVersion()
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	latest, err := latestVersion(ctx)
	if err != nil {
		return warned("CLI version", "current "+current+"; latest unavailable", "Check your network, then run `evs doctor` again.")
	}
	currentSemver := normalizeVersion(current)
	latestSemver := normalizeVersion(latest)
	if currentSemver == "" {
		return warned("CLI version", "development build "+current+"; latest is "+latest, "Use a tagged Everstack release for reliable version checks.")
	}
	if latestSemver == "" {
		return warned("CLI version", "current "+current+"; unrecognized latest version "+latest, "Check https://docs.everstack.ai/getting-started/installation.")
	}
	if semver.Compare(currentSemver, latestSemver) < 0 {
		return warned("CLI version", current+" is behind "+latest, "Run `"+upgradeCommand()+"`.")
	}
	return passed("CLI version", current+" (latest "+latest+")")
}

func checkProviders(cmd *cobra.Command, factory *client.Factory) check {
	resp, err := factory.Providers().ListConfiguredProviders(cmd.Context(), connect.NewRequest(&providersv1.ListConfiguredProvidersRequest{}))
	if err != nil {
		return failed("Providers", cmdutil.MapError(err).Error(), "Verify access, then configure a provider with `evs providers add`.")
	}
	count := 0
	for _, provider := range resp.Msg.GetProviders() {
		if provider.GetIsConfigured() {
			count++
		}
	}
	if count == 0 {
		return failed("Providers", "no providers configured", "Configure a provider with `evs providers add`.")
	}
	return passed("Providers", fmt.Sprintf("%d configured", count))
}

func checkModels(resp *gatewayv1.ListModelsResponse, err error) (check, map[string]struct{}) {
	if err != nil {
		return failed("Model routing", cmdutil.MapError(err).Error(), "Enable at least one model on a configured provider."), nil
	}
	models := make(map[string]struct{})
	for _, provider := range resp.GetProviders() {
		for _, model := range provider.GetModels() {
			models[model] = struct{}{}
		}
	}
	if len(models) == 0 {
		return failed("Model routing", "no models are routable", "Enable at least one model on a configured provider."), models
	}
	return passed("Model routing", fmt.Sprintf("%d models routable", len(models))), models
}

func checkProject(models map[string]struct{}) *check {
	if _, err := os.Stat("agent.yaml"); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	project, err := agentproject.Load(".")
	if err != nil {
		item := failed("Project model", err.Error(), "Fix agent.yaml, then run `evs doctor` again.")
		return &item
	}
	if models == nil {
		item := failed("Project model", "could not verify "+project.Config.Model, "Restore model routing, then check this project again.")
		return &item
	}
	if _, ok := models[project.Config.Model]; !ok {
		item := failed("Project model", project.Config.Model+" is not routable", "Enable this model or change model in agent.yaml.")
		return &item
	}
	item := passed("Project model", project.Config.Model+" is routable")
	return &item
}

func print(cmd *cobra.Command, result report) error {
	if printed, err := cmdutil.PrintStructured(cmd, result); printed {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(result.Checks))
	for _, item := range result.Checks {
		fix := item.Fix
		if fix == "" {
			fix = "-"
		}
		// Keep each check on one table row: some errors span several lines.
		detail := strings.Join(strings.Fields(item.Detail), " ")
		rows = append(rows, []string{strings.ToUpper(item.Status), item.Name, detail, fix})
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Everstack doctor")
	printer.Table([]string{"RESULT", "CHECK", "DETAIL", "FIX"}, rows)
	return nil
}

func passed(name, detail string) check { return check{Name: name, Status: "pass", Detail: detail} }
func warned(name, detail, fix string) check {
	return check{Name: name, Status: "warn", Detail: detail, Fix: fix}
}
func skippedCheck(name string) check {
	return check{Name: name, Status: "skip", Detail: "not checked without a login"}
}
func failed(name, detail, fix string) check {
	return check{Name: name, Status: "fail", Detail: detail, Fix: fix}
}

// normalizeVersion returns a release version (vX.Y.Z) or "". Anything else,
// including git describe output such as v0.1.45-12-gabc1234, is a
// development build.
func normalizeVersion(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if !strings.HasPrefix(value, "v") {
		value = "v" + value
	}
	if !releaseVersion.MatchString(value) || !semver.IsValid(value) {
		return ""
	}
	return value
}

var releaseVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
