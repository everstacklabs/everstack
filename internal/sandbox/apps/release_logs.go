package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

const (
	releaseLogMaxBytes     = 1 << 20
	releaseLogLineBytes    = 4096
	releaseLogPageSize     = 200
	releaseLogCursorPrefix = "v1:"
)

var ErrReleaseLogCursor = errors.New("invalid release log cursor")

type ReleaseLogLine struct {
	Cursor    string    `json:"cursor,omitempty"`
	Phase     string    `json:"phase"`
	Timestamp time.Time `json:"timestamp"`
	Text      string    `json:"text"`
}

type ReleaseLogsPage struct {
	Lines      []ReleaseLogLine `json:"lines"`
	NextCursor string           `json:"next_cursor"`
	HasMore    bool             `json:"has_more"`
}

func (s *Service) ReleaseLogs(ctx context.Context, tenant, id, release, after string) (ReleaseLogsPage, error) {
	if after == "" {
		after = "0"
	}
	value, versioned := strings.CutPrefix(after, releaseLogCursorPrefix)
	cursor, err := strconv.ParseInt(value, 10, 64)
	if err != nil || cursor < 0 || strconv.FormatInt(cursor, 10) != value {
		return ReleaseLogsPage{}, ErrReleaseLogCursor
	}
	if !versioned {
		// Replay the retained tail for clients with a pre-upgrade cursor.
		// Seeking by a legacy global sequence would expose other releases.
		cursor, after = 0, "0"
	}
	allowed := releaseLogsAllowed(ctx, tenant)
	var raw []byte
	err = s.DB.GetContext(ctx, &raw, `SELECT COALESCE((
 SELECT json_agg(json_build_object('cursor',concat($7::text,line.ordinal),
  'phase',line.phase,'timestamp',line.timestamp,'text',line.text) ORDER BY line.ordinal) FROM (
  SELECT GREATEST(r.log_lines_pruned,$4::bigint) + row_number() OVER (ORDER BY l.seq) AS ordinal,
   l.phase,l.timestamp,l.text
  FROM (
   SELECT seq,phase,timestamp,text FROM sandbox_app_release_logs
   WHERE release_id=r.id AND $6 ORDER BY seq
   OFFSET GREATEST($4::bigint-r.log_lines_pruned,0) LIMIT $5
  ) l
 ) AS line), '[]'::json)
 FROM sandbox_app_releases r JOIN sandbox_apps a ON a.label=r.app_label
 JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND r.id=$3
 AND (a.label NOT LIKE 'worker-%' OR $8)`, tenant, id, release, cursor, releaseLogPageSize+1, allowed, releaseLogCursorPrefix, s.Projects.EnabledFor(tenant))
	if err != nil {
		return ReleaseLogsPage{}, err
	}
	page := ReleaseLogsPage{NextCursor: after}
	if err := json.Unmarshal(raw, &page.Lines); err != nil {
		return ReleaseLogsPage{}, err
	}
	if len(page.Lines) > releaseLogPageSize {
		page.HasMore = true
		page.Lines = page.Lines[:releaseLogPageSize]
	}
	if len(page.Lines) > 0 {
		page.NextCursor = page.Lines[len(page.Lines)-1].Cursor
	}
	return page, nil
}

func releaseLogsAllowed(ctx context.Context, tenant string) bool {
	return !retention.Enabled(contextkeys.WithTenantID(ctx, tenant))
}

// Serialize appends with lease changes and promotion so an expired worker
// cannot add lines after a replacement worker starts or a release finishes.
func (s *Service) appendReleaseLogs(ctx context.Context, j job, lines []ReleaseLogLine) error {
	if !j.Pending || len(lines) == 0 || !releaseLogsAllowed(ctx, j.Tenant) {
		return nil
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var label string
	err = tx.GetContext(ctx, &label, `SELECT label FROM sandbox_apps
 WHERE label=$1 AND lease=$2 AND pending_release=$3 AND tenant_id=$4 FOR UPDATE`, j.Label, j.Lease, j.Key, j.Tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_release_logs (release_id,phase,timestamp,text)
 SELECT $1,entry.phase,entry.timestamp,entry.text
 FROM jsonb_to_recordset($2::jsonb) AS entry(phase text,timestamp timestamptz,text text)`, j.Key, raw)
	if err != nil {
		return err
	}
	// Budget each row as its UTF-8 text plus the fixed fields and overhead.
	_, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_release_logs
 WHERE release_id=$1 AND seq IN (
  SELECT seq FROM (
   SELECT seq,SUM(octet_length(text)+64) OVER (ORDER BY seq DESC) AS bytes
   FROM sandbox_app_release_logs WHERE release_id=$1
  ) AS tail WHERE bytes>$2
 )`, j.Key, releaseLogMaxBytes)
	if err != nil {
		return err
	}
	return tx.Commit()
}

type releaseLogCapture struct {
	redactEnv func(string) string
	red       loghistory.Redactor
}

func (c *releaseLogCapture) add(lines []ReleaseLogLine, phase string, at time.Time, output string) []ReleaseLogLine {
	// Replace known environment values before splitting so multiline secrets
	// and the PEM redactor are treated the same way as in sandbox log history.
	output = strings.ReplaceAll(c.redactEnv(output), "\x00", "")
	output = strings.ToValidUTF8(output, "\uFFFD")
	if output == "" {
		return lines
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		text := c.red.Line(strings.TrimSuffix(line, "\r"))
		if len(text) > releaseLogLineBytes {
			end := releaseLogLineBytes
			for !utf8.RuneStart(text[end]) {
				end--
			}
			text = text[:end]
		}
		lines = append(lines, ReleaseLogLine{Phase: phase, Timestamp: at, Text: text})
	}
	return lines
}

func (s *Service) captureReleaseOutput(ctx context.Context, j job, id, phase string, outputs ...string) {
	if !j.Pending || !releaseLogsAllowed(ctx, j.Tenant) {
		return
	}
	c := releaseLogCapture{redactEnv: s.releaseRedactor(ctx, j, id)}
	var lines []ReleaseLogLine
	now := time.Now().UTC()
	for _, output := range outputs {
		lines = c.add(lines, phase, now, output)
	}
	s.saveReleaseOutput(ctx, j, lines)
}

func (s *Service) saveReleaseOutput(ctx context.Context, j job, lines []ReleaseLogLine) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.appendReleaseLogs(ctx, j, lines); err != nil {
		logError("record release output", err)
		return false
	}
	return true
}
