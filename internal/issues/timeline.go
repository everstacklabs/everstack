package issues

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/secretlog"
)

// Caller is who is asking, as the timeline and comment rules need it.
type Caller struct {
	// UserID is the signed-in user, or "" (a plain API key).
	UserID string
	// Admin: a verified owner or admin of the workspace.
	Admin bool
}

// ErrInvalid wraps a validation failure; its text is safe to show.
type ErrInvalid struct{ Msg string }

func (e ErrInvalid) Error() string { return e.Msg }

var labelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,39}$`)

// NormalizeLabel trims and lowercases a label and checks it against
// ^[a-z0-9][a-z0-9._:-]{0,39}$.
func NormalizeLabel(raw string) (string, error) {
	l := strings.ToLower(strings.TrimSpace(raw))
	if !labelRe.MatchString(l) {
		return "", ErrInvalid{"a label is 1 to 40 characters: lowercase letters, digits and . _ : -, starting with a letter or digit"}
	}
	return l, nil
}

// MaxCommentLength is the longest comment body, in characters.
const MaxCommentLength = 10000

// ValidateCommentBody normalizes line endings, trims surrounding blank
// space and checks the length (1 to MaxCommentLength characters). Line
// breaks and tabs are kept; other control characters (NUL included, which
// Postgres rejects) are refused.
func ValidateCommentBody(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrInvalid{"the comment is not valid text"}
	}
	body := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	body = strings.TrimSpace(body)
	for _, r := range body {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return "", ErrInvalid{"the comment has a control character in it"}
		}
	}
	n := utf8.RuneCountInString(body)
	if n == 0 {
		return "", ErrInvalid{"the comment is empty"}
	}
	if n > MaxCommentLength {
		return "", ErrInvalid{"a comment is at most 10,000 characters"}
	}
	return body, nil
}

// maxDisplayLength caps a display label.
const maxDisplayLength = 120

// SanitizeDisplay makes a stored email or name safe to show: control and
// format characters (Unicode Cc and Cf: zero-width and bidi marks, which
// could make one name look like another) dropped, surrounding space
// trimmed, at most 120 characters, and the timeline's own labels ("You",
// "System", "A teammate") refused.
func SanitizeDisplay(raw string) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) > maxDisplayLength {
		out = strings.TrimSpace(string([]rune(out)[:maxDisplayLength]))
	}
	// The labels the timeline itself uses are not names: stored, they would
	// read as the viewer ("You") or as no user at all.
	for _, reserved := range []string{displayYou, displayTeammate, displaySystem} {
		if strings.EqualFold(out, reserved) {
			return ""
		}
	}
	return out
}

// Timeline kinds.
const (
	KindStatus     = "status"
	KindAssignment = "assignment"
	KindLabel      = "label"
	KindComment    = "comment"
	KindFirstSeen  = "first_seen"
	KindRegressed  = "regressed"
	KindGitHub     = "github"
	KindAlert      = "alert"
)

// MaxTimeline caps the timeline a detail returns.
const MaxTimeline = 200

// TimelineEntry is one event in an issue's timeline.
type TimelineEntry struct {
	ID           string
	Kind         string
	Action       string
	ActorDisplay string
	Body         string
	FromStatus   string
	ToStatus     string
	Label        string
	Assignee     string
	CommentID    string
	// URL is the GitHub issue or pull request, for KindGitHub.
	URL string
	// AlertRuleName is the rule that sent a notification, for KindAlert.
	AlertRuleName string
	At            time.Time
	// Editable: the caller may edit or delete it. CanEdit: the caller may
	// edit the body (the author only).
	Editable bool
	CanEdit  bool
	Deleted  bool
	Edited   bool
}

// Display labels for actors.
const (
	displayYou      = "You"
	displayTeammate = "A teammate"
	displaySystem   = "System"
)

// actorDisplay names who did something: "You" for the caller; for anyone
// else their current display as the resolver finds it in this workspace,
// else the snapshot taken when they wrote it (people since removed), else
// "A teammate"; and "System" for changes without a user. Nothing here comes
// from a request.
func actorDisplay(actorID, snapshot string, caller Caller, names map[string]string) string {
	if actorID == "" || actorID == "system" {
		return displaySystem
	}
	if caller.UserID != "" && actorID == caller.UserID {
		return displayYou
	}
	if d := names[actorID]; d != "" {
		return d
	}
	if d := SanitizeDisplay(snapshot); d != "" {
		return d
	}
	return displayTeammate
}

// timelineActors are the user ids a timeline names.
func timelineActors(acts []IssueActivity, comments []Comment) []string {
	ids := make([]string, 0, len(acts)+len(comments))
	for _, a := range acts {
		ids = append(ids, a.Actor)
	}
	for _, c := range comments {
		ids = append(ids, c.AuthorID)
	}
	return ids
}

// displays resolves user ids to displays, or nothing without a resolver or
// when it fails (the timeline then falls back to snapshots).
func (s *Service) displays(ctx context.Context, tenantID string, ids []string) map[string]string {
	if s.names == nil || len(ids) == 0 {
		return nil
	}
	m, err := s.names.Displays(ctx, tenantID, ids)
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("issues: display names could not be read")
	}
	return m
}

// activityKind maps a stored activity action to a timeline kind.
func activityKind(action string) string {
	switch action {
	case ActionAssigned, ActionUnassigned:
		return KindAssignment
	case ActionLabeled, ActionUnlabeled:
		return KindLabel
	case ActionGitHubCreated, ActionGitHubLinked, ActionGitHubUnlinked:
		return KindGitHub
	case ActionAlertNew, ActionAlertRegressed, ActionAlertSpike:
		return KindAlert
	default:
		return KindStatus
	}
}

// legacyActivity is the activity the old activity field carries: status
// changes and assignments, as before labels and GitHub links existed.
func legacyActivity(acts []IssueActivity) []IssueActivity {
	out := make([]IssueActivity, 0, len(acts))
	for _, a := range acts {
		if k := activityKind(a.Action); k == KindStatus || k == KindAssignment {
			out = append(out, a)
		}
	}
	return out
}

// buildTimeline merges stored activity, comments and the derived first seen
// and regressed events, newest first, capped at MaxTimeline. hasMore is set
// when anything was left out, including when a source hit its read cap.
func buildTimeline(acts []IssueActivity, comments []Comment, firstSeen time.Time, regressedAt *time.Time, caller Caller, names map[string]string) (entries []TimelineEntry, hasMore bool) {
	entries = make([]TimelineEntry, 0, len(acts)+len(comments)+2)
	for _, a := range acts {
		e := TimelineEntry{
			ID:           "activity:" + strconv.FormatInt(a.ID, 10),
			Kind:         activityKind(a.Action),
			ActorDisplay: actorDisplay(a.Actor, a.ActorDisplay, caller, names),
			At:           a.CreatedAt,
		}
		switch e.Kind {
		case KindAssignment:
			e.Action, e.Assignee = a.Action, a.Note
		case KindLabel:
			e.Action, e.Label = "added", a.Note
			if a.Action == ActionUnlabeled {
				e.Action = "removed"
			}
		case KindGitHub:
			e.Action, e.URL = strings.TrimPrefix(a.Action, "github_"), a.Note
		case KindAlert:
			e.Action, e.AlertRuleName = strings.TrimPrefix(a.Action, "alert_"), a.Note
		default:
			e.Action, e.FromStatus, e.ToStatus = a.Action, a.FromStatus, a.ToStatus
		}
		entries = append(entries, e)
	}
	for _, c := range comments {
		mine := caller.UserID != "" && c.AuthorID == caller.UserID
		deleted := c.DeletedAt != nil
		e := TimelineEntry{
			ID:           "comment:" + c.ID,
			Kind:         KindComment,
			CommentID:    c.ID,
			ActorDisplay: actorDisplay(c.AuthorID, c.AuthorDisplay, caller, names),
			Body:         c.Body,
			At:           c.CreatedAt,
			Deleted:      deleted,
			Edited:       c.Edited(),
			CanEdit:      mine && !deleted,
			Editable:     !deleted && (mine || (caller.Admin && caller.UserID != "")),
		}
		if deleted {
			e.Body = ""
		}
		entries = append(entries, e)
	}
	if !firstSeen.IsZero() {
		entries = append(entries, TimelineEntry{ID: KindFirstSeen, Kind: KindFirstSeen, At: firstSeen})
	}
	if regressedAt != nil && !regressedAt.IsZero() {
		entries = append(entries, TimelineEntry{ID: KindRegressed, Kind: KindRegressed, At: *regressedAt})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if !entries[i].At.Equal(entries[j].At) {
			return entries[i].At.After(entries[j].At)
		}
		return entries[i].ID > entries[j].ID
	})
	hasMore = len(acts) >= MaxActivityRead || len(comments) >= MaxCommentRead
	if len(entries) > MaxTimeline {
		entries, hasMore = entries[:MaxTimeline], true
	}
	return entries, hasMore
}

// timeline reads what the detail's timeline merges. A failed read degrades
// to fewer entries rather than failing the detail.
func (s *Service) timeline(ctx context.Context, tenantID, fingerprint string, iss Issue, to time.Time, caller Caller) ([]TimelineEntry, []IssueActivity, bool) {
	acts, err := s.pg.ListActivity(ctx, tenantID, fingerprint, MaxActivityRead)
	if err != nil {
		acts = nil
	}
	comments, err := s.pg.ListComments(ctx, tenantID, fingerprint, MaxCommentRead)
	if err != nil {
		comments = nil
	}
	var regressedAt *time.Time
	if iss.Status == StatusRegressed && iss.ResolvedAt != nil {
		if at, err := s.ch.FirstOccurrenceAfter(ctx, tenantID, fingerprint, *iss.ResolvedAt, s.retentionStart(), to); err == nil && !at.IsZero() {
			regressedAt = &at
		}
	}
	names := s.displays(ctx, tenantID, timelineActors(acts, comments))
	entries, more := buildTimeline(acts, comments, iss.FirstSeen, regressedAt, caller, names)
	legacy := legacyActivity(acts)
	if len(legacy) > 50 {
		legacy = legacy[:50]
	}
	return entries, legacy, more
}

// ─── Writes ──────────────────────────────────────────────────────────

// fingerprintRe is the form chFingerprint produces: lower(hex(cityHash64)),
// where hex drops leading zero bytes, so 1 to 8 bytes of lowercase hex.
var fingerprintRe = regexp.MustCompile(`^(?:[0-9a-f]{2}){1,8}$`)

// ValidFingerprint reports whether fp has the form of an issue fingerprint.
func ValidFingerprint(fp string) bool { return fingerprintRe.MatchString(fp) }

func validFingerprint(fp string) error {
	if !ValidFingerprint(fp) {
		return ErrInvalid{"not an issue fingerprint: expected up to 16 lowercase hex characters"}
	}
	return nil
}

// activityActor is the actor of a write: the caller's user id ("system"
// without one), with their display as the server resolves it, kept as the
// fallback for when they are no longer a member.
func (s *Service) activityActor(ctx context.Context, tenantID string, caller Caller) IssueActivity {
	if caller.UserID == "" {
		return IssueActivity{Actor: "system"}
	}
	return IssueActivity{Actor: caller.UserID, ActorDisplay: s.displays(ctx, tenantID, []string{caller.UserID})[caller.UserID]}
}

// AddLabel adds a label to an issue. Labels are triage metadata like status,
// so a caller without a user (an API key) may set them; the timeline names
// the change "System" then.
func (s *Service) AddLabel(ctx context.Context, tenantID string, caller Caller, fingerprint, rawLabel string) (bool, []string, error) {
	if err := validFingerprint(fingerprint); err != nil {
		return false, nil, err
	}
	label, err := NormalizeLabel(rawLabel)
	if err != nil {
		return false, nil, err
	}
	return s.pg.AddLabel(ctx, tenantID, fingerprint, label, s.activityActor(ctx, tenantID, caller))
}

// RemoveLabel removes a label from an issue.
func (s *Service) RemoveLabel(ctx context.Context, tenantID string, caller Caller, fingerprint, rawLabel string) (bool, []string, error) {
	if err := validFingerprint(fingerprint); err != nil {
		return false, nil, err
	}
	label, err := NormalizeLabel(rawLabel)
	if err != nil {
		return false, nil, err
	}
	return s.pg.RemoveLabel(ctx, tenantID, fingerprint, label, s.activityActor(ctx, tenantID, caller))
}

// WorkspaceLabels lists the tenant's labels by use.
func (s *Service) WorkspaceLabels(ctx context.Context, tenantID string) ([]LabelCount, error) {
	return s.pg.WorkspaceLabels(ctx, tenantID)
}

// commentEntry renders one comment as the caller sees it.
func (s *Service) commentEntry(ctx context.Context, tenantID string, c *Comment, caller Caller) TimelineEntry {
	entries, _ := buildTimeline(nil, []Comment{*c}, time.Time{}, nil, caller, s.displays(ctx, tenantID, []string{c.AuthorID}))
	return entries[0]
}

// AddComment posts a comment. It needs a signed-in user.
func (s *Service) AddComment(ctx context.Context, tenantID string, caller Caller, fingerprint, rawBody string) (TimelineEntry, error) {
	if caller.UserID == "" {
		return TimelineEntry{}, ErrNoUser
	}
	if err := validFingerprint(fingerprint); err != nil {
		return TimelineEntry{}, err
	}
	body, err := ValidateCommentBody(rawBody)
	if err != nil {
		return TimelineEntry{}, err
	}
	snapshot := s.displays(ctx, tenantID, []string{caller.UserID})[caller.UserID]
	c, err := s.pg.AddComment(ctx, tenantID, fingerprint, caller.UserID, snapshot, body)
	if err != nil {
		return TimelineEntry{}, err
	}
	return s.commentEntry(ctx, tenantID, c, caller), nil
}

// UpdateComment edits a comment. Only its author may.
func (s *Service) UpdateComment(ctx context.Context, tenantID string, caller Caller, id, rawBody string) (TimelineEntry, error) {
	if caller.UserID == "" {
		return TimelineEntry{}, ErrNoUser
	}
	body, err := ValidateCommentBody(rawBody)
	if err != nil {
		return TimelineEntry{}, err
	}
	c, err := s.pg.UpdateComment(ctx, tenantID, strings.TrimSpace(id), caller.UserID, body)
	if err != nil {
		return TimelineEntry{}, err
	}
	return s.commentEntry(ctx, tenantID, c, caller), nil
}

// DeleteComment deletes a comment for good. Its author or a workspace admin
// may.
func (s *Service) DeleteComment(ctx context.Context, tenantID string, caller Caller, id string) (TimelineEntry, error) {
	if caller.UserID == "" {
		return TimelineEntry{}, ErrNoUser
	}
	c, err := s.pg.DeleteComment(ctx, tenantID, strings.TrimSpace(id), caller.UserID, caller.Admin)
	if err != nil {
		return TimelineEntry{}, err
	}
	return s.commentEntry(ctx, tenantID, c, caller), nil
}

// IsClientError reports errors whose text the RPC layer may return as is.
func IsClientError(err error) bool {
	var inv ErrInvalid
	return errors.As(err, &inv) || errors.Is(err, ErrNoUser) || errors.Is(err, ErrForbidden) ||
		errors.Is(err, ErrNotFound) || errors.Is(err, ErrLabelLimit)
}

// AttrStacktrace is the attribute an event's stack trace rides in.
const AttrStacktrace = "exception.stacktrace"

// Stack trace limits. The SDKs send at most 16 KB; OTel exporters may send
// more. A longer trace keeps its head (the exception and the innermost or
// outermost frames, depending on the language) and its tail.
const (
	maxStacktrace  = 32 * 1024
	stackHeadBytes = 8 * 1024
	stackTailBytes = 24 * 1024
	// lineSnap is how far from a cut truncation looks for a line break.
	lineSnap = 1024
)

// TakeStacktrace removes the stack trace from an event's attributes and
// returns it raw, so only the scrubbed copy reaches the client.
func TakeStacktrace(attrs map[string]string) string {
	st := attrs[AttrStacktrace]
	delete(attrs, AttrStacktrace)
	return st
}

// ScrubStacktrace prepares a stack trace for display: credentials are
// scrubbed (secretlog.ScrubCredentials), and a trace over 32 KB keeps its
// first 8 KB and last 24 KB around a "[... N bytes truncated ...]" marker,
// each cut moved to a line break when one is near.
func ScrubStacktrace(st string) string {
	st = strings.TrimRight(st, "\n")
	if st == "" {
		return ""
	}
	st = secretlog.ScrubCredentials(st)
	if len(st) <= maxStacktrace {
		return st
	}
	head := st[:stackHeadBytes]
	if i := strings.LastIndexByte(head, '\n'); i > 0 && len(head)-i <= lineSnap {
		head = head[:i]
	}
	tail := st[len(st)-stackTailBytes:]
	if i := strings.IndexByte(tail, '\n'); i >= 0 && i < lineSnap && i < len(tail)-1 {
		tail = tail[i+1:]
	}
	head, tail = strings.ToValidUTF8(head, ""), strings.ToValidUTF8(tail, "")
	dropped := len(st) - len(head) - len(tail)
	return head + "\n[... " + strconv.Itoa(dropped) + " bytes truncated ...]\n" + tail
}

// ScrubMessage scrubs credentials from an event's message for display.
func ScrubMessage(msg string) string { return secretlog.ScrubCredentials(msg) }
