package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// runnerAPI is the slice of the platform that `evs agents run` talks to. It
// exists so the session driver can be tested against a fake without a server.
type runnerAPI interface {
	// ResolveAgent finds an agent by exact name, or by id when ref is a UUID.
	// When nothing matches it returns a nil agent plus the names that do
	// exist, so the caller can say what is available.
	ResolveAgent(ctx context.Context, ref string) (*agentsv1.AgentDefinition, []string, error)
	GetAgent(ctx context.Context, id string) (*agentsv1.AgentDefinition, error)
	CreateSession(ctx context.Context, agentID string) (*agentsv1.AgentSession, error)
	GetSession(ctx context.Context, id string) (*agentsv1.AgentSession, error)
	ListSessions(ctx context.Context, agentID string, limit int32) ([]*agentsv1.AgentSession, int32, error)
	// RunTurn starts one turn and returns its event stream. The stream ends
	// after the run's session.end or session.error event.
	RunTurn(ctx context.Context, sessionID, input string) (eventStream, error)
	// SubmitReview answers a human-in-the-loop approval request.
	SubmitReview(ctx context.Context, reviewID string, approve bool, reason string) error
	// StopTurn interrupts the running turn and leaves the session reusable.
	StopTurn(ctx context.Context, sessionID, tenantID string) error
	// SubmitUserInput answers a pending ask_user question.
	SubmitUserInput(ctx context.Context, sessionID, inputID, text string) error
}

// eventStream is the read side of RunTurnStream.
type eventStream interface {
	Receive() bool
	Msg() *agentsv1.AgentEvent
	Err() error
	Close() error
}

// errReviewNotPending means the review is not open on the server: it was
// already resolved, it expired, or it has not been persisted yet.
var errReviewNotPending = errors.New("approval is not pending")

// restTimeout bounds the small REST calls (turn stop, ask_user answer).
const restTimeout = 15 * time.Second

type platformAPI struct {
	f *client.Factory
}

func newPlatformAPI(f *client.Factory) *platformAPI {
	return &platformAPI{f: f}
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func looksLikeUUID(s string) bool {
	return uuidPattern.MatchString(s)
}

func (p *platformAPI) ResolveAgent(ctx context.Context, ref string) (*agentsv1.AgentDefinition, []string, error) {
	var names []string
	limit := int32(500)
	for offset := int32(0); ; offset += limit {
		resp, err := p.f.Agents().ListAgents(ctx, connect.NewRequest(&agentsv1.ListAgentsRequest{
			Limit:         &limit,
			Offset:        &offset,
			IncludeHidden: true,
		}))
		if err != nil {
			return nil, nil, client.MapError(err)
		}
		page := resp.Msg.GetAgents()
		for _, a := range page {
			if a.GetName() == ref || a.GetId() == ref {
				return a, nil, nil
			}
			if !a.GetHidden() {
				names = append(names, a.GetName())
			}
		}
		if len(page) < int(limit) {
			break
		}
	}
	if looksLikeUUID(ref) {
		// Not in the listing (for example a disabled agent): ask for it directly.
		resp, err := p.f.Agents().GetAgent(ctx, connect.NewRequest(&agentsv1.GetAgentRequest{Id: ref}))
		if err == nil && resp.Msg.GetAgent() != nil {
			return resp.Msg.GetAgent(), nil, nil
		}
		if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			return nil, nil, mapRunnerError(err)
		}
	}
	return nil, names, nil
}

func (p *platformAPI) GetAgent(ctx context.Context, id string) (*agentsv1.AgentDefinition, error) {
	resp, err := p.f.Agents().GetAgent(ctx, connect.NewRequest(&agentsv1.GetAgentRequest{Id: id}))
	if err != nil {
		return nil, mapRunnerError(err)
	}
	return resp.Msg.GetAgent(), nil
}

func (p *platformAPI) CreateSession(ctx context.Context, agentID string) (*agentsv1.AgentSession, error) {
	resp, err := p.f.Agents().CreateSession(ctx, connect.NewRequest(&agentsv1.CreateSessionRequest{
		AgentId: agentID,
	}))
	if err != nil {
		return nil, mapRunnerError(err)
	}
	return resp.Msg.GetSession(), nil
}

func (p *platformAPI) GetSession(ctx context.Context, id string) (*agentsv1.AgentSession, error) {
	resp, err := p.f.Agents().GetSession(ctx, connect.NewRequest(&agentsv1.GetSessionRequest{Id: id}))
	if err != nil {
		return nil, mapRunnerError(err)
	}
	return resp.Msg.GetSession(), nil
}

func (p *platformAPI) ListSessions(ctx context.Context, agentID string, limit int32) ([]*agentsv1.AgentSession, int32, error) {
	resp, err := p.f.Agents().ListSessions(ctx, connect.NewRequest(&agentsv1.ListSessionsRequest{
		AgentId: &agentID,
		Limit:   &limit,
	}))
	if err != nil {
		return nil, 0, mapRunnerError(err)
	}
	return resp.Msg.GetSessions(), resp.Msg.GetTotal(), nil
}

func (p *platformAPI) RunTurn(ctx context.Context, sessionID, input string) (eventStream, error) {
	stream, err := p.f.AgentsStreaming().RunTurnStream(ctx, connect.NewRequest(&agentsv1.RunTurnStreamRequest{
		SessionId:       sessionID,
		UserInput:       input,
		EnableStreaming: true,
	}))
	if err != nil {
		return nil, mapRunnerError(err)
	}
	return stream, nil
}

func (p *platformAPI) SubmitReview(ctx context.Context, reviewID string, approve bool, reason string) error {
	action := agentsv1.ApprovalAction_APPROVAL_ACTION_DENY
	if approve {
		action = agentsv1.ApprovalAction_APPROVAL_ACTION_APPROVE
	}
	resp, err := p.f.Agents().SubmitReview(ctx, connect.NewRequest(&agentsv1.SubmitReviewRequest{
		ReviewId:   reviewID,
		Action:     action,
		Reason:     reason,
		ResolvedBy: "evs-cli",
	}))
	if err != nil {
		return mapRunnerError(err)
	}
	// The server reports a refused decision as accepted=false with no error.
	if !resp.Msg.GetAccepted() {
		if strings.Contains(resp.Msg.GetMessage(), "not pending") {
			return errReviewNotPending
		}
		return fmt.Errorf("approval was not accepted: %s", resp.Msg.GetMessage())
	}
	return nil
}

func (p *platformAPI) StopTurn(ctx context.Context, sessionID, tenantID string) error {
	path := "/v1/agents/sessions/" + url.PathEscape(sessionID) + "/turns/stop"
	return p.postJSON(ctx, path, map[string]string{"tenant_id": tenantID})
}

func (p *platformAPI) SubmitUserInput(ctx context.Context, sessionID, inputID, text string) error {
	path := "/v1/agents/sessions/" + url.PathEscape(sessionID) + "/user-input"
	return p.postJSON(ctx, path, map[string]string{"input_id": inputID, "text": text})
}

// postJSON calls one of the REST endpoints that have no Connect RPC. Both
// endpoints answer with a small JSON object carrying "error" on failure.
func (p *platformAPI) postJSON(ctx context.Context, path string, body any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.f.APIURL(), "/")+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.f.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var decoded struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &decoded)
	msg := decoded.Error
	if msg == "" {
		msg = decoded.Message
	}
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return errors.New("not authenticated - run `evs login` first")
	case http.StatusNotFound:
		if msg == "" {
			msg = "not found"
		}
		return fmt.Errorf("%s (HTTP 404)", msg)
	}
	if msg == "" {
		return fmt.Errorf("request failed (HTTP %d)", resp.StatusCode)
	}
	return fmt.Errorf("%s (HTTP %d)", msg, resp.StatusCode)
}

// mapRunnerError turns transport errors into text a person can act on. It
// builds on client.MapError and adds the cases that matter while running an
// agent: a session that cannot take another turn, and an expired login.
func mapRunnerError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		msg := connectErr.Message()
		switch connectErr.Code() {
		case connect.CodeUnauthenticated:
			return errors.New("your login has expired or is missing - run `evs login`, then try again")
		case connect.CodeFailedPrecondition:
			if strings.Contains(msg, "cancelled") {
				return errors.New("this session was cancelled and cannot take another turn - start a new one")
			}
			return errors.New(msg)
		case connect.CodeResourceExhausted:
			if strings.Contains(msg, "maximum turns") {
				return errors.New("this session reached the agent's maximum number of turns - start a new one")
			}
		case connect.CodeInternal:
			if strings.Contains(msg, "already running") {
				return errors.New("a turn is already running in this session - wait for it to finish, or stop it from the dashboard")
			}
		case connect.CodeCanceled:
			return context.Canceled
		}
	}
	return client.MapError(err)
}
