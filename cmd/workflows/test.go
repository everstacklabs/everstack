package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/lib/secretlog"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/testsuite"
	"github.com/spf13/cobra"
)

type testFlags struct {
	suiteFile, caseName, input, vars, pins, through, toolInputs, expect, headers string
	live, failFast, showOutput                                                   bool
}

type suiteReport struct {
	WorkflowID string             `json:"workflow_id" yaml:"workflow_id"`
	Live       bool               `json:"live" yaml:"live"`
	Total      int                `json:"total" yaml:"total"`
	Passed     int                `json:"passed" yaml:"passed"`
	Results    []testsuite.Result `json:"results" yaml:"results"`
}

func newTestCmd() *cobra.Command {
	var flags testFlags
	cmd := &cobra.Command{
		Use:   "test <name|id>",
		Short: "Test a draft or run an exported Studio suite",
		Long:  "Test one snapshot of a Studio workflow. Tests skip history and workflow state commits. External calls require --live and can change data, send messages or spend credits. Failed checks exit with status 1.",
		Example: strings.TrimSpace(`evs workflows test triage --input 'A duplicate charge' --through classify
  evs workflows test orders --input @order.json --variables '{"threshold":50}' --expect Review
  evs workflows test support --through search_issues --tool-inputs '{"query":"refund"}' --pins @pins.json
  evs workflows test orders --suite studio-tests.json -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return flags.run(cmd, args[0]) },
	}
	f := cmd.Flags()
	f.StringVarP(&flags.suiteFile, "suite", "f", "", "Studio suite JSON file or - for stdin")
	f.StringVar(&flags.caseName, "case", "", "run one suite case by exact name")
	f.StringVarP(&flags.input, "input", "d", "", "user input as text, JSON, @file or @-")
	f.StringVar(&flags.vars, "variables", "{}", "case variables as JSON, @file or @-")
	f.StringVar(&flags.pins, "pins", "{}", "pinned outputs keyed by step ID as JSON, @file or @-")
	f.StringVar(&flags.through, "through", "", "stop after this step ID")
	f.StringVar(&flags.toolInputs, "tool-inputs", "", "test one connected tool using a JSON object, @file or @- with --through")
	f.StringVar(&flags.expect, "expect", "", "check the response for exact equality")
	f.StringVar(&flags.headers, "headers-file", "", "JSON file of test metadata, kept separate from the suite")
	f.BoolVar(&flags.live, "live", false, "allow real calls to unpinned integrations")
	f.BoolVar(&flags.failFast, "fail-fast", false, "stop after the first failed case")
	f.BoolVar(&flags.showOutput, "show-output", false, "include response text, which may contain private data")
	for _, name := range []string{"input", "variables", "pins", "through", "tool-inputs", "expect"} {
		cmd.MarkFlagsMutuallyExclusive("suite", name)
	}
	return cmd
}

func readTestData(cmd *cobra.Command, value string) ([]byte, error) {
	if !strings.HasPrefix(value, "@") {
		if len(value) > testsuite.MaxBytes {
			return nil, errors.New("test input exceeds 4 MiB")
		}
		return []byte(value), nil
	}
	path := strings.TrimPrefix(value, "@")
	reader := cmd.InOrStdin()
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		reader = file
	}
	data, err := io.ReadAll(io.LimitReader(reader, testsuite.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > testsuite.MaxBytes {
		return nil, errors.New("test input exceeds 4 MiB")
	}
	return data, nil
}

func (f testFlags) load(cmd *cobra.Command) (testsuite.Suite, error) {
	var suite testsuite.Suite
	if f.suiteFile != "" {
		raw, err := readTestData(cmd, "@"+f.suiteFile)
		if err != nil {
			return suite, err
		}
		suite, err = testsuite.Parse(raw)
		if err != nil {
			return suite, err
		}
		if f.caseName != "" {
			var matched []testsuite.Case
			for _, c := range suite.Cases {
				if c.Name == f.caseName {
					matched = append(matched, c)
				}
			}
			if len(matched) != 1 {
				return suite, errors.New("--case must match exactly one suite case")
			}
			suite.Cases = matched
		}
		return suite, nil
	}
	if cmd.Flags().Changed("suite") {
		return suite, errors.New("--suite requires a file or -")
	}
	if f.caseName != "" {
		return suite, errors.New("--case requires --suite")
	}
	if cmd.Flags().Changed("through") && strings.TrimSpace(f.through) == "" {
		return suite, errors.New("--through requires a step ID")
	}
	input, err := readTestData(cmd, f.input)
	if err != nil {
		return suite, err
	}
	test := testsuite.Case{Name: "Manual test", Input: string(input), Through: f.through, Assertions: []testsuite.Check{}}
	if cmd.Flags().Changed("tool-inputs") {
		data, err := readTestData(cmd, f.toolInputs)
		if err != nil {
			return suite, err
		}
		if f.through == "" || json.Unmarshal(data, &test.ToolInputs) != nil || test.ToolInputs == nil {
			return suite, errors.New("--tool-inputs requires a JSON object and --through <tool-id>")
		}
	}
	vars, err := readTestData(cmd, f.vars)
	if err != nil {
		return suite, err
	}
	if json.Unmarshal(vars, &test.Variables) != nil || test.Variables == nil {
		return suite, errors.New("--variables expects a JSON object")
	}
	pins, err := readTestData(cmd, f.pins)
	if err != nil {
		return suite, err
	}
	if json.Unmarshal(pins, &suite.Pins) != nil || suite.Pins == nil {
		return suite, errors.New("--pins expects JSON objects keyed by step ID")
	}
	if cmd.Flags().Changed("expect") {
		test.Assertions = append(test.Assertions, testsuite.Check{Kind: "equals", Expected: f.expect})
	}
	suite.Version = 1
	suite.Cases = []testsuite.Case{test}
	return suite, nil
}

func (f testFlags) run(cmd *cobra.Command, value string) error {
	suite, err := f.load(cmd)
	if err != nil {
		return err
	}
	var metadata map[string]string
	if f.headers != "" {
		raw, err := readTestData(cmd, "@"+f.headers)
		if err != nil {
			return err
		}
		if json.Unmarshal(raw, &metadata) != nil || metadata == nil {
			return errors.New("--headers-file expects a JSON object of strings")
		}
	}
	if err := contract.ValidateTestMetadata(metadata); err != nil {
		return err
	}
	var secrets []string
	for _, value := range metadata {
		kind := ""
		if strings.Contains(value, ":") {
			kind = "basic"
		}
		secrets = append(secrets, contract.CredentialForms(kind, value)...)
	}
	mask := contract.Redactor(secrets)
	factory, err := newFactory(cmd)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	workflow, err := resolveWorkflow(ctx, factory, value)
	if err != nil {
		return err
	}
	tests, err := suite.Prepare(workflow, metadata, f.live)
	if err != nil {
		return err
	}
	report := suiteReport{WorkflowID: workflow.Id, Live: f.live, Total: len(tests)}
	for _, test := range tests {
		if ctx.Err() != nil {
			return &cmdutil.ExitCodeError{Code: 130}
		}
		result, err := invokeTest(ctx, factory, test)
		if ctx.Err() != nil {
			return &cmdutil.ExitCodeError{Code: 130}
		}
		if err != nil {
			return err
		}
		if !f.showOutput {
			result.Response = ""
		}
		result.Response = secretlog.ScrubCredentials(mask.Replace(result.Response))
		result.Error = secretlog.ScrubCredentials(mask.Replace(result.Error))
		if result.Passed {
			report.Passed++
		}
		report.Results = append(report.Results, result)
		if !result.Passed && f.failFast {
			break
		}
	}
	if err := printSuite(cmd, report); err != nil {
		return err
	}
	if report.Passed != report.Total {
		return &cmdutil.ExitCodeError{Code: 1}
	}
	return nil
}

func invokeTest(ctx context.Context, factory *client.Factory, test testsuite.Invocation) (testsuite.Result, error) {
	stream, err := factory.WorkflowsStreaming().TestWorkflow(ctx, connect.NewRequest(test.Request))
	if err != nil {
		return testsuite.Result{}, cmdutil.MapError(err)
	}
	defer stream.Close()
	observation := testsuite.Observation{Case: test.Case}
	received := false
	for stream.Receive() {
		received = true
		observation.Add(stream.Msg())
	}
	// A missing RPC, expired session or unsupported gateway is never an
	// invitation to fall back to ExecuteWorkflow.
	if !received && stream.Err() != nil {
		return testsuite.Result{}, cmdutil.MapError(stream.Err())
	}
	return observation.Finish(stream.Err()), nil
}

func printSuite(cmd *cobra.Command, report suiteReport) error {
	if handled, err := cmdutil.PrintStructured(cmd, report); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(report.Results))
	for _, r := range report.Results {
		status := "PASS"
		if !r.Passed {
			status = "FAIL"
		}
		var failures []string
		for i, a := range r.Checks {
			if !a.Passed {
				failures = append(failures, strings.TrimSpace(fmt.Sprintf("#%d %s %s", i+1, a.Kind, a.NodeID)))
			}
		}
		if r.Error != "" {
			failures = append(failures, r.Error)
		}
		rows = append(rows, []string{status, r.Name, strconv.Itoa(r.Steps), fmt.Sprintf("%d ms", r.DurationMS), strings.Join(failures, ", ")})
	}
	printer.Table([]string{"STATUS", "CASE", "STEPS", "DURATION", "FAILED CHECKS"}, rows)
	mode := "isolated"
	if report.Live {
		mode = "live"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%d of %d passed (%s)\n", report.Passed, report.Total, mode)
	for _, r := range report.Results {
		if r.Response != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n", r.Name, r.Response)
		}
	}
	return nil
}
