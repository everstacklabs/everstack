// Package coding manages small, versioned source bundles and detached edit/test
// tasks. A model proposes text only. The host never runs project commands.
package coding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/agents/revision"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/pmezard/go-difflib/difflib"
)

var (
	ErrInvalid     = errors.New("invalid project request")
	ErrMissing     = errors.New("project or task not found")
	ErrConflict    = errors.New("the project or task changed, refresh and retry")
	ErrBusy        = errors.New("project or instance has reached its active task limit")
	ErrQuota       = errors.New("project storage limit reached")
	ErrInterrupted = errors.New("task is no longer active")
	requestID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{7,79}$`)
	safePath       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)
	modelName      = regexp.MustCompile(`^@?[A-Za-z0-9_][A-Za-z0-9_./:@+-]{0,159}$`)
)

func invalid(reason string) error { return fmt.Errorf("%w: %s", ErrInvalid, reason) }
func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return (unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') || unicode.Is(unicode.Bidi_Control, r)
	}) && loghistory.RedactString(s) == s
}

type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type Source struct {
	Runner   string `json:"runner"`
	TestPath string `json:"test_path"`
	Files    []File `json:"files"`
}

type Project struct {
	ID, Name, Digest string
	Head, Version    int
	SavedAt          time.Time
	Source
}

// Canonical ordering makes the digest stable across file picker order. The
// immutable test entry and runtime are included, not just the file bytes.
func (s Source) Canonical() (Source, error) {
	if len(s.Files) < 2 || len(s.Files) > 24 {
		return Source{}, invalid("include a test entry and source, up to 24 files")
	}
	ext := path.Ext(s.TestPath)
	if !(s.Runner == "python" && ext == ".py" || s.Runner == "node" && (ext == ".js" || ext == ".mjs" || ext == ".cjs")) {
		return Source{}, invalid("choose a test file that matches the runtime")
	}
	sources := make([]revision.File, 0, len(s.Files))
	byPath := make(map[string]File, len(s.Files))
	total := 0
	for _, f := range s.Files {
		total += len(f.Content)
		if total > 48<<10 || !validText(f.Content, 24<<10) || strings.Count(f.Content, "\n") > 1500 {
			return Source{}, invalid("use plain text without credentials, up to 24 KiB and 1,500 lines per file, 48 KiB total")
		}
		if len(f.Path) > 160 || !safePath.MatchString(f.Path) || !validText(f.Path, 160) {
			return Source{}, invalid("use simple relative paths without hidden files")
		}
		switch path.Ext(f.Path) {
		case ".py", ".js", ".cjs", ".mjs", ".json", ".txt", ".md", ".csv":
		default:
			return Source{}, invalid("only Python, JavaScript, JSON, Markdown, CSV and text files are supported")
		}
		sources = append(sources, revision.File{Path: f.Path, Content: []byte(f.Content)})
		byPath[f.Path] = f
	}
	if strings.TrimSpace(byPath[s.TestPath].Content) == "" {
		return Source{}, invalid("include a nonempty test entry")
	}
	m, err := revision.NewManifest(sources, nil)
	if err != nil {
		return Source{}, invalid("each file needs a unique, relative path")
	}
	s.Files = make([]File, len(m.Files))
	for i, file := range m.Files {
		for dir := path.Dir(file.Path); dir != "."; dir = path.Dir(dir) {
			if _, exists := byPath[dir]; exists {
				return Source{}, invalid("a file cannot also be a folder")
			}
		}
		s.Files[i] = byPath[file.Path]
	}
	return s, nil
}

func digest(v any) string {
	// Inputs are validated structs containing only concrete JSON types.
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Model output is data, never a command, patch program or arbitrary file tree.
func proposed(current Source, response string) (Source, error) {
	var edit struct {
		Changes []struct {
			Path    string  `json:"path"`
			Content *string `json:"content"`
		} `json:"changes"`
	}
	if len(response) > 128<<10 {
		return Source{}, ErrInvalid
	}
	text := strings.TrimSpace(response)
	if (strings.HasPrefix(text, "```json\n") || strings.HasPrefix(text, "```\n")) && strings.HasSuffix(text, "\n```") {
		_, text, _ = strings.Cut(text, "\n")
		text = strings.TrimSuffix(text, "\n```")
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if d.Decode(&edit) != nil || d.Decode(&struct{}{}) != io.EOF || len(edit.Changes) == 0 || len(edit.Changes) >= len(current.Files) {
		return Source{}, ErrInvalid
	}
	current.Files = slices.Clone(current.Files)
	indices := map[string]int{}
	for i, f := range current.Files {
		if f.Path != current.TestPath {
			indices[f.Path] = i
		}
	}
	for _, change := range edit.Changes {
		idx, ok := indices[change.Path]
		if !ok || change.Content == nil {
			return Source{}, ErrInvalid
		}
		current.Files[idx].Content = *change.Content
		delete(indices, change.Path)
	}
	return current.Canonical()
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	last := len(parts) - 1
	if parts[last] == "" {
		return parts[:last]
	}
	parts[last] += "\n\\ No newline at end of file\n"
	return parts
}

// Only replacements of existing files are allowed. Both inputs are canonical.
func Diff(base, next Source) (string, error) {
	if len(base.Files) != len(next.Files) || base.Runner != next.Runner || base.TestPath != next.TestPath {
		return "", ErrConflict
	}
	var out strings.Builder
	for i, old := range base.Files {
		updated := next.Files[i]
		if updated.Path != old.Path {
			return "", ErrConflict
		}
		if updated.Content == old.Content {
			continue
		}
		if old.Path == base.TestPath {
			return "", ErrConflict
		}
		if err := difflib.WriteUnifiedDiff(&out, difflib.UnifiedDiff{A: lines(old.Content), B: lines(updated.Content), FromFile: "a/" + old.Path, ToFile: "b/" + old.Path, Context: 3}); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}
