// Package githubtest is a fake GitHub REST API for tests: App JWT reads
// (GET /app, GET /app/installations/{id}), installation tokens, the
// installation repository list, and issue and pull request create and read.
// It records which App (the JWT issuer) and which installation token served
// each request, so tests can assert the App chosen for an installation.
package githubtest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// KeyPEM returns a fresh RSA private key in PKCS#1 PEM, for github.NewApp.
func KeyPEM() string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

// App is a GitHub App as GET /app returns it.
type App struct {
	ID          int64             `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	HTMLURL     string            `json:"html_url"`
	Owner       Account           `json:"owner"`
	Permissions map[string]string `json:"permissions"`
	Events      []string          `json:"events"`
}

// Account is a user or organization.
type Account struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// Installation is an installation as GET /app/installations/{id} returns it.
type Installation struct {
	ID          int64             `json:"id"`
	AppID       int64             `json:"app_id"`
	Account     Account           `json:"account"`
	Permissions map[string]string `json:"permissions"`
	HTMLURL     string            `json:"html_url"`
	// Repos are the installation's selected repositories.
	Repos []Repo `json:"-"`
}

// Repo is a repository.
type Repo struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Private  bool   `json:"private"`
}

// Item is an issue or pull request in a repository.
type Item struct {
	ID          int64
	Number      int
	Title       string
	Body        string
	State       string
	StateReason string
	PullRequest bool
	Merged      bool
}

// Request is one request the fake served.
type Request struct {
	Method string
	// Path is the escaped path as sent, so tests can check escaping.
	Path string
	// AppID is the JWT issuer for App calls; InstallationID the
	// installation whose token was used.
	AppID          int64
	InstallationID int64
	Body           string
}

// Server is the fake. Mutate its fields under Lock/Unlock (or before the
// first request).
type Server struct {
	*httptest.Server

	mu            sync.Mutex
	Apps          map[int64]*App
	Installations map[int64]*Installation
	// Items by "owner/name" (lowercase), then number.
	Items    map[string]map[int]*Item
	Requests []Request
	// Fail makes a path prefix answer with a status (and, with FailBody,
	// that raw body).
	Fail     map[string]int
	FailBody map[string]string
	// FailHeaders are headers sent with a Fail response for that prefix.
	FailHeaders map[string]map[string]string
	// Malformed makes a path prefix answer 200/201 with this raw body.
	Malformed map[string]string

	nextID  int64
	tokens  map[string]int64
	tokenNo int
}

// New starts a fake GitHub.
func New() *Server {
	s := &Server{
		Apps:          map[int64]*App{},
		Installations: map[int64]*Installation{},
		Items:         map[string]map[int]*Item{},
		Fail:          map[string]int{},
		FailBody:      map[string]string{},
		FailHeaders:   map[string]map[string]string{},
		Malformed:     map[string]string{},
		tokens:        map[string]int64{},
		nextID:        9000,
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

func (s *Server) Lock()   { s.mu.Lock() }
func (s *Server) Unlock() { s.mu.Unlock() }

// RequestsSnapshot copies the requests served so far.
func (s *Server) RequestsSnapshot() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.Requests...)
}

// AddItem stores an issue or pull request and returns it.
func (s *Server) AddItem(fullName string, it Item) *Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.ToLower(fullName)
	if s.Items[key] == nil {
		s.Items[key] = map[int]*Item{}
	}
	if it.ID == 0 {
		s.nextID++
		it.ID = s.nextID
	}
	if it.State == "" {
		it.State = "open"
	}
	cp := it
	s.Items[key][it.Number] = &cp
	return &cp
}

// Item returns a stored item, or nil.
func (s *Server) Item(fullName string, number int) *Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Items[strings.ToLower(fullName)][number]
}

func jwtIssuer(auth string) int64 {
	tok := strings.TrimPrefix(auth, "Bearer ")
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Iss string `json:"iss"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return 0
	}
	id, _ := strconv.ParseInt(claims.Iss, 10, 64)
	return id
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := r.URL.EscapedPath()
	auth := r.Header.Get("Authorization")
	req := Request{Method: r.Method, Path: path}
	var body map[string]string
	if r.Body != nil {
		var raw strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			raw.Write(buf[:n])
			if err != nil {
				break
			}
		}
		req.Body = raw.String()
		_ = json.Unmarshal([]byte(req.Body), &body)
	}
	if strings.HasPrefix(auth, "Bearer ") {
		req.AppID = jwtIssuer(auth)
	} else if strings.HasPrefix(auth, "token ") {
		req.InstallationID = s.tokens[strings.TrimPrefix(auth, "token ")]
	}
	s.Requests = append(s.Requests, req)

	for prefix, status := range s.Fail {
		if strings.HasPrefix(path, prefix) {
			for k, v := range s.FailHeaders[prefix] {
				w.Header().Set(k, v)
			}
			w.WriteHeader(status)
			if b, ok := s.FailBody[prefix]; ok {
				_, _ = w.Write([]byte(b))
			} else {
				_, _ = w.Write([]byte(`{"message":"failure injected"}`))
			}
			return
		}
	}
	for prefix, raw := range s.Malformed {
		if strings.HasPrefix(path, prefix) {
			status := http.StatusOK
			if r.Method == http.MethodPost {
				status = http.StatusCreated
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(raw))
			return
		}
	}

	seg := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case r.Method == http.MethodGet && path == "/app":
		app := s.Apps[req.AppID]
		if app == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "A JSON web token could not be decoded"})
			return
		}
		writeJSON(w, http.StatusOK, app)

	case len(seg) == 3 && seg[0] == "app" && seg[1] == "installations" && r.Method == http.MethodGet:
		id, _ := strconv.ParseInt(seg[2], 10, 64)
		inst := s.Installations[id]
		if inst == nil || inst.AppID != req.AppID {
			notFound(w)
			return
		}
		writeJSON(w, http.StatusOK, inst)

	case len(seg) == 4 && seg[0] == "app" && seg[1] == "installations" && seg[3] == "access_tokens" && r.Method == http.MethodPost:
		id, _ := strconv.ParseInt(seg[2], 10, 64)
		inst := s.Installations[id]
		if inst == nil || inst.AppID != req.AppID {
			notFound(w)
			return
		}
		s.tokenNo++
		tok := fmt.Sprintf("ghs_fake_%d_%d", id, s.tokenNo)
		s.tokens[tok] = id
		writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})

	case r.Method == http.MethodGet && path == "/installation/repositories":
		inst := s.Installations[req.InstallationID]
		if inst == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
			return
		}
		perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if perPage <= 0 {
			perPage = 30
		}
		if page <= 0 {
			page = 1
		}
		start := (page - 1) * perPage
		out := []Repo{}
		for i := start; i < len(inst.Repos) && i < start+perPage; i++ {
			out = append(out, inst.Repos[i])
		}
		writeJSON(w, http.StatusOK, map[string]any{"total_count": len(inst.Repos), "repositories": out})

	case len(seg) >= 4 && seg[0] == "repos":
		s.serveRepo(w, r, req, seg, body)

	default:
		notFound(w)
	}
}

func (s *Server) repoOf(inst *Installation, owner, name string) *Repo {
	for i := range inst.Repos {
		if strings.EqualFold(inst.Repos[i].FullName, owner+"/"+name) {
			return &inst.Repos[i]
		}
	}
	return nil
}

func (s *Server) itemJSON(owner, name string, it *Item) map[string]any {
	kind := "issues"
	if it.PullRequest {
		kind = "pull"
	}
	m := map[string]any{
		"id": it.ID, "number": it.Number, "title": it.Title, "state": it.State,
		"html_url": fmt.Sprintf("https://github.com/%s/%s/%s/%d", owner, name, kind, it.Number),
	}
	if it.StateReason != "" {
		m["state_reason"] = it.StateReason
	} else {
		m["state_reason"] = nil
	}
	if it.PullRequest {
		pr := map[string]any{"html_url": m["html_url"]}
		if it.Merged {
			pr["merged_at"] = time.Now().UTC().Format(time.RFC3339)
		} else {
			pr["merged_at"] = nil
		}
		m["pull_request"] = pr
	}
	return m
}

func (s *Server) serveRepo(w http.ResponseWriter, r *http.Request, req Request, seg []string, body map[string]string) {
	inst := s.Installations[req.InstallationID]
	if inst == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	owner, name := seg[1], seg[2]
	repo := s.repoOf(inst, owner, name)
	if repo == nil {
		notFound(w)
		return
	}
	key := strings.ToLower(repo.FullName)
	switch {
	case len(seg) == 4 && seg[3] == "issues" && r.Method == http.MethodPost:
		if inst.Permissions["issues"] != "write" {
			writeJSON(w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
			return
		}
		if s.Items[key] == nil {
			s.Items[key] = map[int]*Item{}
		}
		n := len(s.Items[key]) + 1
		for s.Items[key][n] != nil {
			n++
		}
		s.nextID++
		it := &Item{ID: s.nextID, Number: n, Title: body["title"], Body: body["body"], State: "open"}
		s.Items[key][n] = it
		writeJSON(w, http.StatusCreated, s.itemJSON(owner, name, it))

	case len(seg) == 5 && (seg[3] == "issues" || seg[3] == "pulls") && r.Method == http.MethodGet:
		n, err := strconv.Atoi(seg[4])
		it := s.Items[key][n]
		if err != nil || it == nil || (seg[3] == "pulls" && !it.PullRequest) {
			notFound(w)
			return
		}
		if seg[3] == "issues" {
			writeJSON(w, http.StatusOK, s.itemJSON(owner, name, it))
			return
		}
		m := s.itemJSON(owner, name, it)
		delete(m, "pull_request")
		delete(m, "state_reason")
		m["merged"] = it.Merged
		if it.Merged {
			m["merged_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		writeJSON(w, http.StatusOK, m)

	default:
		notFound(w)
	}
}

// CredentialEnv sets the credential-encryption environment a store needs to
// save and read per-tenant App credentials in a test.
func CredentialEnv(t interface{ Setenv(key, value string) }) {
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("g", 44))
	t.Setenv("EVS_CREDENTIAL_KEY_ID", "v1")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "")
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", "githubtest-legacy-secret")
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "true")
}
