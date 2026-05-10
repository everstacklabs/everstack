// everstack-eval — CI/CD gating CLI.
//
// Triggers an eval run against a remote Everstack instance, polls for
// completion, and exits nonzero if the resulting scores regress against
// a baseline run OR fall below per-scorer thresholds.
//
// Designed for direct use in CI workflows: a failing run blocks the PR.
//
// Usage:
//
//   everstack-eval run \
//     --dataset <dataset_id> \
//     --target-type chat \
//     --target-id @openai/gpt-4o-mini \
//     --scorer <score_config_id> [--scorer ...] \
//     [--threshold scorer_name=0.9] [--threshold ...] \
//     [--baseline <run_id>] \
//     [--name "PR-1234"] \
//     [--api-key $EVERSTACK_API_KEY] \
//     [--base-url $EVERSTACK_BASE_URL] \
//     [--timeout 30m]
//
// Exit codes:
//   0  — all thresholds met, no regression
//   1  — usage / network / server error
//   2  — eval completed but failed threshold check
//   3  — eval completed but regressed against baseline
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	datasetspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	datasetsconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	exitOK             = 0
	exitUsageOrServer  = 1
	exitThresholdFail  = 2
	exitRegression     = 3
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string     { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(exitUsageOrServer)
	}

	switch os.Args[1] {
	case "run":
		os.Exit(runCmd(os.Args[2:]))
	case "version", "-v", "--version":
		fmt.Println("everstack-eval dev")
		os.Exit(exitOK)
	case "help", "-h", "--help":
		printUsage()
		os.Exit(exitOK)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", os.Args[1])
		printUsage()
		os.Exit(exitUsageOrServer)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `everstack-eval — CI/CD score gating CLI

Subcommands:
  run    Trigger an eval run and gate on the result

Run "everstack-eval run --help" for run-specific flags.

Environment:
  EVERSTACK_API_KEY    API key (alternative to --api-key)
  EVERSTACK_BASE_URL   Base URL (alternative to --base-url, default https://api.everstack.ai)`)
}

func runCmd(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)

	datasetID := fs.String("dataset", "", "Dataset id to evaluate against (required)")
	targetType := fs.String("target-type", "chat", "Eval target type: chat, agent, completion")
	targetID := fs.String("target-id", "", "Eval target id (model name, agent id, etc.)")
	scorerIDs := stringSliceFlag{}
	fs.Var(&scorerIDs, "scorer", "Score config id (repeat for multiple)")
	thresholds := stringSliceFlag{}
	fs.Var(&thresholds, "threshold", `Threshold predicate "name=value" or "name>=value" (repeat)`)
	baseline := fs.String("baseline", "", "Baseline eval-run id to diff against (optional)")
	name := fs.String("name", "", "Eval run name (defaults to timestamped)")
	apiKey := fs.String("api-key", os.Getenv("EVERSTACK_API_KEY"), "API key")
	baseURL := fs.String("base-url", envOr("EVERSTACK_BASE_URL", "https://api.everstack.ai"), "Base URL")
	timeoutFlag := fs.Duration("timeout", 30*time.Minute, "Max time to wait for run to finish")
	pollInterval := fs.Duration("poll-interval", 5*time.Second, "Poll interval while waiting")
	quiet := fs.Bool("quiet", false, "Suppress progress lines")

	if err := fs.Parse(args); err != nil {
		return exitUsageOrServer
	}

	if *datasetID == "" || *apiKey == "" || len(scorerIDs) == 0 {
		fs.Usage()
		fmt.Fprintln(os.Stderr, "\n--dataset, --api-key (or EVERSTACK_API_KEY), and at least one --scorer are required.")
		return exitUsageOrServer
	}

	parsedThresholds, err := parseThresholds(thresholds)
	if err != nil {
		fmt.Fprintf(os.Stderr, "threshold parse error: %v\n", err)
		return exitUsageOrServer
	}

	httpClient := &http.Client{
		Timeout: 0, // streaming-friendly; per-call deadlines via ctx.
		Transport: &headerRoundTripper{
			base:    http.DefaultTransport,
			headers: map[string]string{"x-api-key": *apiKey, "Authorization": "Bearer " + *apiKey},
		},
	}

	evalClient := datasetsconnect.NewEvalServiceClient(httpClient, *baseURL)

	ctx, cancel := context.WithTimeout(context.Background(), *timeoutFlag)
	defer cancel()

	runName := *name
	if runName == "" {
		runName = "everstack-eval " + time.Now().UTC().Format("2006-01-02T15:04:05Z")
	}

	logf := func(format string, args ...interface{}) {
		if !*quiet {
			fmt.Fprintf(os.Stderr, format+"\n", args...)
		}
	}

	createReq := &datasetspb.CreateEvalRunRequest{
		DatasetId:       *datasetID,
		Name:            runName,
		EvalTargetType:  *targetType,
		EvalTargetId:    targetID,
		ScorerConfigIds: scorerIDs,
	}
	createResp, err := evalClient.CreateEvalRun(ctx, connect.NewRequest(createReq))
	if err != nil {
		fmt.Fprintf(os.Stderr, "CreateEvalRun: %v\n", err)
		return exitUsageOrServer
	}
	runID := createResp.Msg.GetEvalRun().GetId()
	logf("eval run created: %s", runID)
	logf("polling for completion (timeout %s)…", *timeoutFlag)

	// Poll
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(os.Stderr, "timeout waiting for eval run to finish")
			return exitUsageOrServer
		default:
		}

		getResp, err := evalClient.GetEvalRun(ctx, connect.NewRequest(&datasetspb.GetEvalRunRequest{Id: runID}))
		if err != nil {
			fmt.Fprintf(os.Stderr, "GetEvalRun: %v\n", err)
			return exitUsageOrServer
		}
		run := getResp.Msg.GetEvalRun()
		status := strings.ToLower(run.GetStatus())
		logf("  status=%s completed=%d failed=%d total=%d",
			status, run.GetCompletedItems(), run.GetFailedItems(), run.GetTotalItems())
		if status == "completed" || status == "failed" || status == "cancelled" {
			return gateOnResult(ctx, evalClient, run, parsedThresholds, *baseline, logf)
		}
		time.Sleep(*pollInterval)
	}
}

type thresholdPredicate struct {
	scorer string
	op     string // ">=" or "==" or "<="
	value  float64
}

func parseThresholds(specs []string) ([]thresholdPredicate, error) {
	out := make([]thresholdPredicate, 0, len(specs))
	for _, s := range specs {
		op := "=="
		// Recognise >=, <=, =, == in priority order.
		switch {
		case strings.Contains(s, ">="):
			op = ">="
		case strings.Contains(s, "<="):
			op = "<="
		}
		var name, rhs string
		switch op {
		case ">=", "<=":
			parts := strings.SplitN(s, op, 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid threshold %q", s)
			}
			name = strings.TrimSpace(parts[0])
			rhs = strings.TrimSpace(parts[1])
		default:
			parts := strings.SplitN(s, "=", 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid threshold %q", s)
			}
			name = strings.TrimSpace(parts[0])
			rhs = strings.TrimSpace(parts[1])
		}
		v, err := strconv.ParseFloat(rhs, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid threshold value in %q: %w", s, err)
		}
		out = append(out, thresholdPredicate{scorer: name, op: op, value: v})
	}
	return out, nil
}

func gateOnResult(
	ctx context.Context,
	client datasetsconnect.EvalServiceClient,
	run *datasetspb.EvalRun,
	thresholds []thresholdPredicate,
	baseline string,
	logf func(string, ...interface{}),
) int {
	scores := extractScoreSummary(run)
	logf("scores: %v", scores)

	// 1. Threshold gate
	fail := false
	for _, t := range thresholds {
		got, ok := scores[t.scorer]
		if !ok {
			fmt.Fprintf(os.Stderr, "threshold %q: scorer not present in run\n", t.scorer)
			fail = true
			continue
		}
		passed := evalOp(t.op, got, t.value)
		if !passed {
			fmt.Fprintf(os.Stderr, "FAIL %s: got %.4f, want %s %.4f\n", t.scorer, got, t.op, t.value)
			fail = true
		} else {
			logf("PASS %s: got %.4f %s %.4f", t.scorer, got, t.op, t.value)
		}
	}
	if fail {
		return exitThresholdFail
	}

	// 2. Regression vs baseline
	if baseline != "" {
		cmpResp, err := client.CompareEvalRuns(ctx, connect.NewRequest(&datasetspb.CompareEvalRunsRequest{
			EvalRunIds: []string{baseline, run.GetId()},
		}))
		if err != nil {
			fmt.Fprintf(os.Stderr, "CompareEvalRuns: %v\n", err)
			return exitUsageOrServer
		}
		hasRegression := readRegressionFlag(cmpResp.Msg.GetComparison())
		if hasRegression {
			fmt.Fprintln(os.Stderr, "REGRESSION detected vs baseline; blocking.")
			return exitRegression
		}
		logf("no regression vs baseline %s", baseline)
	}

	logf("all gates passed.")
	return exitOK
}

func evalOp(op string, got, want float64) bool {
	switch op {
	case ">=":
		return got >= want
	case "<=":
		return got <= want
	default:
		return got == want
	}
}

// extractScoreSummary pulls per-scorer mean values out of the EvalRun.
// score_summary is a google.protobuf.Struct, so we navigate it as a map.
func extractScoreSummary(run *datasetspb.EvalRun) map[string]float64 {
	out := map[string]float64{}
	summary := run.GetScoreSummary()
	if summary == nil {
		return out
	}
	for name, val := range summary.GetFields() {
		// Each scorer summary is itself a struct with a "mean" field.
		if val == nil {
			continue
		}
		nested := val.GetStructValue()
		if nested == nil {
			// Sometimes the summary is flat numeric values
			if n := val.GetNumberValue(); n != 0 || val.GetKind() != nil {
				out[name] = n
			}
			continue
		}
		if meanVal, ok := nested.GetFields()["mean"]; ok && meanVal != nil {
			out[name] = meanVal.GetNumberValue()
		} else if avgVal, ok := nested.GetFields()["avg"]; ok && avgVal != nil {
			out[name] = avgVal.GetNumberValue()
		}
	}
	return out
}

// readRegressionFlag inspects the CompareEvalRuns `comparison` struct
// for a regression signal. The eval-runner emits this as a top-level
// `has_regression` or `hasRegression` boolean (see
// internal/services/eval_runner/regression.go). Accept either spelling.
func readRegressionFlag(s *structpb.Struct) bool {
	if s == nil {
		return false
	}
	fields := s.GetFields()
	for _, k := range []string{"has_regression", "hasRegression", "regressed"} {
		v, ok := fields[k]
		if !ok || v == nil {
			continue
		}
		if v.GetBoolValue() {
			return true
		}
	}
	return false
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// headerRoundTripper injects auth headers on every outgoing request.
type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range h.headers {
		if clone.Header.Get(k) == "" {
			clone.Header.Set(k, v)
		}
	}
	return h.base.RoundTrip(clone)
}
