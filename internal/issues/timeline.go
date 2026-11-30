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

	"github.com/everstacklabs/everstack/internal/lib/secretlog"
)

// Caller is who is asking, as the timeline and comment rules need it.
type Caller struct {
	// UserID is the signed-in user, or "" (a plain API key).
	UserID string
	// Admin: a verified owner or admin of the workspace.
	Admin bool
	// Display is the caller's name or email as the console sent it: a label
	// stored with what they write, never used to authorize.
	Display string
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

// maxDisplayLength caps a stored display label.
const maxDisplayLength = 120

// SanitizeDisplay makes a client-sent display label safe to store and show:
// control characters dropped, surrounding space trimmed, at most 120
// characters, and the timeline's own labels ("You", "System", "A teammate")
// refused.
func SanitizeDisplay(raw string) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsControl(r) {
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
	At           time.Time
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

// actorDisplay names who did something: "You" for the caller, the stored
// snapshot for anyone else, "A teammate" when none was stored, and "System"
// for changes without a user.
func actorDisplay(actorID, snapshot string, caller Caller) string {
	if actorID == "" || actorID == "system" {
		return displaySystem
	}
	if caller.UserID != "" && actorID == caller.UserID {
		return displayYou
	}
	if snapshot != "" {
		return snapshot
	}
	return displayTeammate
}

// activityKind maps a stored activity action to a timeline kind.
func activityKind(action string) string {
	switch action {
	case ActionAssigned, ActionUnassigned:
		return KindAssignment
	case ActionLabeled, ActionUnlabeled:
		return KindLabel
	default:
		return KindStatus
	}
}

// legacyActivity is the activity the old activity field carries: status
// changes and assignments, as before labels existed.
func legacyActivity(acts []IssueActivity) []IssueActivity {
	out := make([]IssueActivity, 0, len(acts))
	for _, a := range acts {
		if activityKind(a.Action) != KindLabel {
			out = append(out, a)
		}
	}
	return out
}

// buildTimeline merges stored activity, comments and the derived first seen
// and regressed events, newest first, capped at MaxTimeline. hasMore is set
// when anything was left out, including when a source hit its read cap.
func buildTimeline(acts []IssueActivity, comments []Comment, firstSeen time.Time, regressedAt *time.Time, caller Caller) (entries []TimelineEntry, hasMore bool) {
	entries = make([]TimelineEntry, 0, len(acts)+len(comments)+2)
	for _, a := range acts {
		e := TimelineEntry{
			ID:           "activity:" + strconv.FormatInt(a.ID, 10),
			Kind:         activityKind(a.Action),
			ActorDisplay: actorDisplay(a.Actor, a.ActorDisplay, caller),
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
			ActorDisplay: actorDisplay(c.AuthorID, c.AuthorDisplay, caller),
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
	entries, more := buildTimeline(acts, comments, iss.FirstSeen, regressedAt, caller)
	legacy := legacyActivity(acts)
	if len(legacy) > 50 {
		legacy = legacy[:50]
	}
	return entries, legacy, more
}

// ─── Writes ──────────────────────────────────────────────────────────

func validFingerprint(fp string) error {
	if fp == "" || len(fp) > 128 {
		return ErrInvalid{"fingerprint required"}
	}
	return nil
}

func activityActor(caller Caller) IssueActivity {
	actor := caller.UserID
	if actor == "" {
		actor = "system"
	}
	return IssueActivity{Actor: actor, ActorDisplay: SanitizeDisplay(caller.Display)}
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
	return s.pg.AddLabel(ctx, tenantID, fingerprint, label, activityActor(caller))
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
	return s.pg.RemoveLabel(ctx, tenantID, fingerprint, label, activityActor(caller))
}

// WorkspaceLabels lists the tenant's labels by use.
func (s *Service) WorkspaceLabels(ctx context.Context, tenantID string) ([]LabelCount, error) {
	return s.pg.WorkspaceLabels(ctx, tenantID)
}

// commentEntry renders one comment as the caller sees it.
func commentEntry(c *Comment, caller Caller) TimelineEntry {
	entries, _ := buildTimeline(nil, []Comment{*c}, time.Time{}, nil, caller)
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
	c, err := s.pg.AddComment(ctx, tenantID, fingerprint, caller.UserID, SanitizeDisplay(caller.Display), body)
	if err != nil {
		return TimelineEntry{}, err
	}
	return commentEntry(c, caller), nil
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
	return commentEntry(c, caller), nil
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
	return commentEntry(c, caller), nil
}

// IsClientError reports errors whose text the RPC layer may return as is.
func IsClientError(err error) bool {
	var inv ErrInvalid
	return errors.As(err, &inv) || errors.Is(err, ErrNoUser) || errors.Is(err, ErrForbidden) ||
		errors.Is(err, ErrNotFound) || errors.Is(err, ErrLabelLimit)
}

// AttrStacktrace is the attribute an event's stack trace rides in.
const AttrStacktrace = "exception.stacktrace"

// maxStacktrace caps a returned stack trace. The SDKs send at most 16 KB;
// OTel exporters may send more. The tail is kept, where the failing frame is.
const maxStacktrace = 32 * 1024

// lineSnap is how far past the cut ScrubStacktrace looks for a line start.
const lineSnap = 1024

// TakeStacktrace removes the stack trace from an event's attributes and
// returns it raw, so only the scrubbed copy reaches the client.
func TakeStacktrace(attrs map[string]string) string {
	st := attrs[AttrStacktrace]
	delete(attrs, AttrStacktrace)
	return st
}

func ScrubStacktrace(st string) string {
	st = strings.TrimRight(st, "\n")
	if st == "" {
		return ""
	}
	st = secretlog.Redact(st)
	if len(st) > maxStacktrace {
		cut := st[len(st)-maxStacktrace:]
		// Start at a line when one begins near the cut; a single huge line
		// is cut mid-line rather than dropped whole.
		if i := strings.IndexByte(cut, '\n'); i >= 0 && i < lineSnap && i < len(cut)-1 {
			cut = cut[i+1:]
		}
		st = "...\n" + strings.ToValidUTF8(cut, "")
	}
	return st
}
