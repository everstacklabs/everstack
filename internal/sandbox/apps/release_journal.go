package apps

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// Read newest first so a burst keeps its tail. Encode before crossing the
// guest API because the byte cap can cut through a UTF-8 character.
const releaseJournalScript = `journalctl -q -a --reverse -n "$2" -o json --output-fields=MESSAGE,PRIORITY --no-pager "$1" _TRANSPORT=stdout 2>/dev/null | head -c "$3" | base64 -w0`

type releaseJournal struct {
	filter  string
	phase   string
	cursor  string
	state   journalState
	capture releaseLogCapture
}

func (s *Service) followReleaseOutput(ctx context.Context, j job, id, phase, filter string, run func() error) error {
	if !j.Pending || !releaseLogsAllowed(ctx, j.Tenant) {
		return run()
	}
	journal := releaseJournal{
		filter: filter, phase: phase,
		capture: releaseLogCapture{redactEnv: s.Runtime.ReleaseOutputRedactor(ctx, j.Tenant, id)},
	}
	// Read in parallel with the command so polling clients see output before
	// the command exits. The final read follows the last in-flight sample.
	done := make(chan error, 1)
	go func() { done <- run() }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			journal.poll(ctx, s, j, id)
			return err
		case <-ticker.C:
			journal.poll(ctx, s, j, id)
		}
	}
}

func (r *releaseJournal) poll(ctx context.Context, s *Service, j job, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalPollTimeout)
	defer cancel()
	result, err := s.Runtime.ObserveExec(ctx, j.Tenant, id, sandbox.ExecRequest{
		Command: []string{"sh", "-c", releaseJournalScript, "sh", r.filter, strconv.Itoa(journalPollLines), strconv.Itoa(journalReadBytes)},
		Timeout: journalPollTimeout, MaxOutputBytes: 700 << 10,
	})
	if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
		return
	}
	entries, _, _ := parseJournalOutput(result.Stdout)
	if len(entries) == 0 || entries[0].cursor == r.cursor {
		return
	}
	latest := entries[0].cursor
	for i, e := range entries {
		if e.cursor == r.cursor {
			entries = entries[:i]
			break
		}
	}
	slices.Reverse(entries)
	// Stage parser state with the output so a failed write can be retried
	// without skipping entries or losing multiline redaction state.
	next := *r
	var lines []ReleaseLogLine
	now := time.Now().UTC()
	for _, entry := range entries {
		lines = next.capture.add(lines, r.phase, next.state.clamp(entry.at, now).UTC(), entry.text)
	}
	if s.saveReleaseOutput(ctx, j, lines) {
		next.cursor = latest
		*r = next
	}
}
