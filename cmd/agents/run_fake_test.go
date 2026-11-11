package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// fakeAgentServer speaks the real wire protocol (Connect for AgentsService,
// REST for turn stop and ask_user answers) and replays event sequences shaped
// like the ones the agent runtime emits. The scenario is picked by a keyword
// in the user's message, so one server can back every test and a manual
// session under a pty.
type fakeAgentServer struct {
	agentsconnect.UnimplementedAgentsServiceHandler

	// delay paces streamed events. Tests keep it at zero.
	delay time.Duration

	mu       sync.Mutex
	sessions map[string]*agentsv1.AgentSession
	order    []string // session ids, oldest first
	nextID   int
	reviews  map[string]chan string // review id -> decision
	inputs   map[string]chan string // input id -> answer
	stops    map[string]chan struct{}

	// Recorded calls, for assertions.
	stopCalls   []string
	reviewCalls []string
	answerCalls []string
}

const (
	fakeAgentID   = "11111111-1111-4111-8111-111111111111"
	fakeAgentName = "demo-agent"
	fakeTenantID  = "22222222-2222-4222-8222-222222222222"
	fakeModel     = "claude-sonnet-5"
)

func newFakeAgentServer() *fakeAgentServer {
	return &fakeAgentServer{
		sessions: map[string]*agentsv1.AgentSession{},
		reviews:  map[string]chan string{},
		inputs:   map[string]chan string{},
		stops:    map[string]chan struct{}{},
	}
}

// handler mounts the Connect service and the two REST endpoints.
func (s *fakeAgentServer) handler() http.Handler {
	mux := http.NewServeMux()
	path, h := agentsconnect.NewAgentsServiceHandler(s)
	mux.Handle(path, h)
	mux.HandleFunc("POST /v1/agents/sessions/{id}/turns/stop", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		s.stopCalls = append(s.stopCalls, id)
		if ch, ok := s.stops[id]; ok {
			select {
			case <-ch:
			default:
				close(ch)
			}
		}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	})
	mux.HandleFunc("POST /v1/agents/sessions/{id}/user-input", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			InputID string `json:"input_id"`
			Text    string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.answerCalls = append(s.answerCalls, body.Text)
		ch, ok := s.inputs[body.InputID]
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "user input " + body.InputID + " is not pending"})
			return
		}
		ch <- body.Text
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	})
	return mux
}

func startFakeAgentServer(t *testing.T) (*fakeAgentServer, *httptest.Server) {
	t.Helper()
	fake := newFakeAgentServer()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)
	return fake, srv
}

func (s *fakeAgentServer) agent() *agentsv1.AgentDefinition {
	return &agentsv1.AgentDefinition{Id: fakeAgentID, TenantId: fakeTenantID, Name: fakeAgentName, Model: fakeModel, Enabled: true}
}

func (s *fakeAgentServer) ListAgents(context.Context, *connect.Request[agentsv1.ListAgentsRequest]) (*connect.Response[agentsv1.ListAgentsResponse], error) {
	return connect.NewResponse(&agentsv1.ListAgentsResponse{Agents: []*agentsv1.AgentDefinition{
		s.agent(),
		{Id: "33333333-3333-4333-8333-333333333333", Name: "other-agent", Model: "gpt-5.5"},
	}}), nil
}

func (s *fakeAgentServer) GetAgent(_ context.Context, req *connect.Request[agentsv1.GetAgentRequest]) (*connect.Response[agentsv1.GetAgentResponse], error) {
	if req.Msg.GetId() != fakeAgentID {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent not found"))
	}
	return connect.NewResponse(&agentsv1.GetAgentResponse{Agent: s.agent()}), nil
}

func (s *fakeAgentServer) CreateSession(_ context.Context, req *connect.Request[agentsv1.CreateSessionRequest]) (*connect.Response[agentsv1.CreateSessionResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", s.nextID)
	session := &agentsv1.AgentSession{
		Id:        id,
		TenantId:  fakeTenantID,
		AgentId:   req.Msg.GetAgentId(),
		Status:    agentsv1.SessionStatus_SESSION_STATUS_CREATED,
		CreatedAt: timestamppb.Now(),
		UpdatedAt: timestamppb.Now(),
	}
	s.sessions[id] = session
	s.order = append(s.order, id)
	return connect.NewResponse(&agentsv1.CreateSessionResponse{Session: session}), nil
}

func (s *fakeAgentServer) GetSession(_ context.Context, req *connect.Request[agentsv1.GetSessionRequest]) (*connect.Response[agentsv1.GetSessionResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[req.Msg.GetId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	return connect.NewResponse(&agentsv1.GetSessionResponse{Session: session}), nil
}

func (s *fakeAgentServer) ListSessions(_ context.Context, req *connect.Request[agentsv1.ListSessionsRequest]) (*connect.Response[agentsv1.ListSessionsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*agentsv1.AgentSession
	for i := len(s.order) - 1; i >= 0; i-- { // most recent first, like the platform
		session := s.sessions[s.order[i]]
		if req.Msg.AgentId != nil && session.GetAgentId() != req.Msg.GetAgentId() {
			continue
		}
		// The listing carries no turns.
		out = append(out, &agentsv1.AgentSession{
			Id: session.GetId(), TenantId: session.GetTenantId(), AgentId: session.GetAgentId(),
			Status: session.GetStatus(), TurnCount: session.GetTurnCount(), TotalTokens: session.GetTotalTokens(),
			CreatedAt: session.GetCreatedAt(), UpdatedAt: session.GetUpdatedAt(), Summary: session.GetSummary(),
		})
		if limit := int(req.Msg.GetLimit()); limit > 0 && len(out) >= limit {
			break
		}
	}
	return connect.NewResponse(&agentsv1.ListSessionsResponse{Sessions: out}), nil
}

func (s *fakeAgentServer) SubmitReview(_ context.Context, req *connect.Request[agentsv1.SubmitReviewRequest]) (*connect.Response[agentsv1.SubmitReviewResponse], error) {
	action := "approve"
	if req.Msg.GetAction() == agentsv1.ApprovalAction_APPROVAL_ACTION_DENY {
		action = "deny"
	}
	s.mu.Lock()
	s.reviewCalls = append(s.reviewCalls, action)
	ch, ok := s.reviews[req.Msg.GetReviewId()]
	if ok {
		delete(s.reviews, req.Msg.GetReviewId())
	}
	s.mu.Unlock()
	if !ok {
		// Same shape as the platform: refused decisions are not errors.
		return connect.NewResponse(&agentsv1.SubmitReviewResponse{
			Accepted: false,
			Message:  "review " + req.Msg.GetReviewId() + " is not pending (already resolved, expired, or not found)",
		}), nil
	}
	ch <- action
	return connect.NewResponse(&agentsv1.SubmitReviewResponse{Accepted: true}), nil
}

// fakeTurn sends the events of one scripted turn.
type fakeTurn struct {
	s       *fakeAgentServer
	ctx     context.Context
	stream  *connect.ServerStream[agentsv1.AgentEvent]
	session string
	turn    int32
	stop    chan struct{}
	text    strings.Builder
	usage   [2]int32 // prompt, completion
}

var errFakeStopped = errors.New("turn stopped")

func (t *fakeTurn) send(ev *agentsv1.AgentEvent) error {
	select {
	case <-t.stop:
		return errFakeStopped
	case <-t.ctx.Done():
		return t.ctx.Err()
	default:
	}
	if ev.SessionId == "" {
		ev.SessionId = t.session
	}
	if ev.TurnNumber == 0 && !strings.HasPrefix(ev.Type, "session.") {
		ev.TurnNumber = t.turn
	}
	if err := t.stream.Send(ev); err != nil {
		return err
	}
	if t.s.delay > 0 {
		select {
		case <-time.After(t.s.delay):
		case <-t.stop:
			return errFakeStopped
		case <-t.ctx.Done():
			return t.ctx.Err()
		}
	}
	return nil
}

// say streams assistant text word by word, as one model call.
func (t *fakeTurn) say(text string) error {
	if err := t.send(&agentsv1.AgentEvent{Type: evLLMStart}); err != nil {
		return err
	}
	words := strings.SplitAfter(text, " ")
	for _, w := range words {
		t.text.WriteString(w)
		if err := t.send(&agentsv1.AgentEvent{Type: evLLMChunk, TextDelta: w}); err != nil {
			return err
		}
	}
	t.usage[0] += 900
	t.usage[1] += int32(len(words))
	return t.send(&agentsv1.AgentEvent{Type: evLLMEnd, PromptTokens: 900, CompletionTokens: int32(len(words)), TotalTokens: 900 + int32(len(words))})
}

// think is a model call that produces tool calls and no text.
func (t *fakeTurn) think() error {
	if err := t.send(&agentsv1.AgentEvent{Type: evLLMStart}); err != nil {
		return err
	}
	t.usage[0] += 800
	t.usage[1] += 20
	return t.send(&agentsv1.AgentEvent{Type: evLLMEnd, PromptTokens: 800, CompletionTokens: 20, TotalTokens: 820})
}

func (t *fakeTurn) tool(id, name, args, result string, ok bool, ms int64) error {
	if err := t.send(&agentsv1.AgentEvent{Type: evToolCallStart, ToolCallId: id, ToolName: name, ToolArgs: args}); err != nil {
		return err
	}
	return t.toolEnd(id, name, result, ok, ms)
}

func (t *fakeTurn) toolEnd(id, name, result string, ok bool, ms int64) error {
	ev := &agentsv1.AgentEvent{Type: evToolCallEnd, ToolCallId: id, ToolName: name, ToolResult: result, ToolSuccess: ok, ToolDurationMs: ms}
	if !ok {
		ev.Type = evToolCallError
		ev.Error = result
		ev.ToolResult = ""
	}
	return t.send(ev)
}

func (s *fakeAgentServer) RunTurnStream(ctx context.Context, req *connect.Request[agentsv1.RunTurnStreamRequest], stream *connect.ServerStream[agentsv1.AgentEvent]) error {
	id := req.Msg.GetSessionId()
	input := req.Msg.GetUserInput()

	s.mu.Lock()
	session, ok := s.sessions[id]
	if !ok {
		s.mu.Unlock()
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if session.GetStatus() == agentsv1.SessionStatus_SESSION_STATUS_CANCELLED {
		s.mu.Unlock()
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("session is cancelled and cannot be restarted"))
	}
	stop := make(chan struct{})
	s.stops[id] = stop
	turnNumber := int32(len(session.GetTurns())) + 1
	if session.GetSummary() == "" {
		session.Summary = input
	}
	s.mu.Unlock()

	t := &fakeTurn{s: s, ctx: ctx, stream: stream, session: id, turn: turnNumber, stop: stop}
	_ = stream.Send(&agentsv1.AgentEvent{Type: evSessionStart, SessionId: id})
	_ = stream.Send(&agentsv1.AgentEvent{Type: evTurnStart, SessionId: id, TurnNumber: turnNumber})

	finish := "stop"
	var runErr string
	err := s.script(t, input)
	switch {
	case err == nil:
	case errors.Is(err, errFakeStopped):
		finish = "interrupted"
	case ctx.Err() != nil:
		return nil // the client went away
	default:
		runErr = err.Error()
	}

	turn := &agentsv1.AgentSessionTurn{
		Id: fmt.Sprintf("turn-%d", turnNumber), SessionId: id, TurnNumber: turnNumber,
		UserInput: input, AssistantOutput: t.text.String(),
		PromptTokens: t.usage[0], CompletionTokens: t.usage[1], TotalTokens: t.usage[0] + t.usage[1],
		Status: agentsv1.TurnStatus_TURN_STATUS_COMPLETED,
	}
	if strings.Contains(input, "nostream") {
		turn.AssistantOutput = "This reply was not streamed."
	}
	s.mu.Lock()
	session.Turns = append(session.Turns, turn)
	session.TurnCount = int32(len(session.Turns))
	session.TotalTokens += turn.TotalTokens
	session.Status = agentsv1.SessionStatus_SESSION_STATUS_WAITING_FOR_INPUT
	session.UpdatedAt = timestamppb.Now()
	delete(s.stops, id)
	s.mu.Unlock()

	if runErr != "" {
		// Like the runtime: a failed run ends with session.error and no turn.end.
		return stream.Send(&agentsv1.AgentEvent{Type: evSessionError, SessionId: id, FinishReason: "error", Error: runErr})
	}
	_ = stream.Send(&agentsv1.AgentEvent{
		Type: evTurnEnd, SessionId: id, TurnNumber: turnNumber, FinishReason: finish,
		PromptTokens: t.usage[0], CompletionTokens: t.usage[1], TotalTokens: t.usage[0] + t.usage[1],
	})
	return stream.Send(&agentsv1.AgentEvent{
		Type: evSessionEnd, SessionId: id, FinishReason: finish,
		PromptTokens: t.usage[0], CompletionTokens: t.usage[1], TotalTokens: t.usage[0] + t.usage[1],
	})
}

// script plays the scenario named in the user's message.
func (s *fakeAgentServer) script(t *fakeTurn, input string) error {
	has := func(word string) bool { return strings.Contains(strings.ToLower(input), word) }
	switch {
	case has("nostream"):
		return t.think()

	case has("error"):
		_ = t.send(&agentsv1.AgentEvent{Type: evLLMStart})
		_ = t.send(&agentsv1.AgentEvent{Type: evLLMEnd, Error: "model not found: claude-sonnet-5"})
		return errors.New("LLM call failed: model not found: claude-sonnet-5")

	case has("ratelimit"):
		_ = t.send(&agentsv1.AgentEvent{Type: evLLMStart})
		if err := t.send(&agentsv1.AgentEvent{Type: evLLMEnd, Error: "rate limited, retrying in 15s (attempt 1/3)"}); err != nil {
			return err
		}
		return t.say("Back after the retry.")

	case has("parallel"):
		if err := t.think(); err != nil {
			return err
		}
		_ = t.send(&agentsv1.AgentEvent{Type: evToolCallStart, ToolCallId: "call_a", ToolName: "web_fetch", ToolArgs: `{"url":"https://example.com/a"}`})
		_ = t.send(&agentsv1.AgentEvent{Type: evToolCallStart, ToolCallId: "call_b", ToolName: "web_fetch", ToolArgs: `{"url":"https://example.com/b"}`})
		if err := t.toolEnd("call_b", "web_fetch", "HTTP 404 from https://example.com/b", false, 180); err != nil {
			return err
		}
		if err := t.toolEnd("call_a", "web_fetch", "<title>Example A</title> Example Domain", true, 640); err != nil {
			return err
		}
		return t.say("Page A loaded, page B returned 404.")

	case has("stuck"):
		// A turn that ignores the stop request, to exercise detaching.
		for i := 0; i < 2000; i++ {
			if err := t.stream.Send(&agentsv1.AgentEvent{Type: evLLMChunk, SessionId: t.session, TurnNumber: t.turn, TextDelta: "."}); err != nil {
				return err
			}
			select {
			case <-time.After(50 * time.Millisecond):
			case <-t.ctx.Done():
				return t.ctx.Err()
			}
		}
		return nil

	case has("elsewhere"):
		// An approval that someone else answers (dashboard, or the timeout).
		if err := t.think(); err != nil {
			return err
		}
		const review = "rev-0002"
		if err := t.send(&agentsv1.AgentEvent{Type: evApprovalRequested, ReviewId: review, PendingToolCalls: []*agentsv1.PendingToolCall{
			{ToolCallId: "call_x", ToolName: "web_fetch", ToolArgs: `{"url":"https://example.com"}`},
		}}); err != nil {
			return err
		}
		select {
		case <-time.After(400 * time.Millisecond):
		case <-t.ctx.Done():
			return t.ctx.Err()
		}
		if err := t.send(&agentsv1.AgentEvent{Type: evApprovalResolved, ReviewId: review, ApprovalAction: "deny", FinishReason: "deny"}); err != nil {
			return err
		}
		return t.say("The request was denied before you answered.")

	case has("approve"):
		if err := t.think(); err != nil {
			return err
		}
		const review = "rev-0001"
		decided := make(chan string, 1)
		s.mu.Lock()
		s.reviews[review] = decided
		s.mu.Unlock()
		args := `{"command":"rm -rf ./build","timeout_seconds":30}`
		if err := t.send(&agentsv1.AgentEvent{Type: evApprovalRequested, ReviewId: review, PendingToolCalls: []*agentsv1.PendingToolCall{
			{ToolCallId: "call_rm", ToolName: "sandbox_shell", ToolArgs: args},
		}}); err != nil {
			return err
		}
		var action string
		select {
		case action = <-decided:
		case <-t.stop:
			_ = t.stream.Send(&agentsv1.AgentEvent{Type: evApprovalCancelled, SessionId: t.session, ReviewId: review, FinishReason: "context_cancelled"})
			return errFakeStopped
		case <-t.ctx.Done():
			return t.ctx.Err()
		}
		if err := t.send(&agentsv1.AgentEvent{Type: evApprovalResolved, ReviewId: review, ApprovalAction: action, FinishReason: action}); err != nil {
			return err
		}
		if action == "deny" {
			return t.say("Understood, I left the build directory alone.")
		}
		if err := t.tool("call_rm", "sandbox_shell", args, "removed 42 files", true, 310); err != nil {
			return err
		}
		return t.say("Removed the build directory.")

	case has("ask"):
		if err := t.think(); err != nil {
			return err
		}
		const inputID = "input-0001"
		answered := make(chan string, 1)
		s.mu.Lock()
		s.inputs[inputID] = answered
		s.mu.Unlock()
		args := `{"question":"Which environment should I deploy to?","input_type":"single_select","options":["staging",{"label":"production","description":"needs a second approver"}]}`
		_ = t.send(&agentsv1.AgentEvent{Type: evToolCallStart, ToolCallId: "call_ask", ToolName: toolAskUser, ToolArgs: args})
		if err := t.send(&agentsv1.AgentEvent{Type: evUserInputRequested, UserInputId: inputID}); err != nil {
			return err
		}
		var answer string
		select {
		case answer = <-answered:
		case <-t.stop:
			_ = t.stream.Send(&agentsv1.AgentEvent{Type: evUserInputCancelled, SessionId: t.session, UserInputId: inputID, FinishReason: "context_cancelled"})
			return errFakeStopped
		case <-t.ctx.Done():
			return t.ctx.Err()
		}
		_ = t.send(&agentsv1.AgentEvent{Type: evUserInputReceived, UserInputId: inputID})
		if err := t.toolEnd("call_ask", toolAskUser, answer, true, 4200); err != nil {
			return err
		}
		return t.say("Deploying to " + answer + ".")

	case has("spawn"):
		if err := t.think(); err != nil {
			return err
		}
		args := `{"task":"Audit the repository for hard-coded secrets and report the file paths."}`
		_ = t.send(&agentsv1.AgentEvent{Type: evToolCallStart, ToolCallId: "call_spawn", ToolName: toolSpawnAgent, ToolArgs: args})
		_ = t.send(&agentsv1.AgentEvent{Type: evSpawnStart})
		// The child loop runs under its own session id; its events are
		// forwarded on the parent stream.
		child := "spawn_tree01_1"
		_ = t.send(&agentsv1.AgentEvent{Type: evTurnStart, SessionId: child, TurnNumber: 1})
		_ = t.send(&agentsv1.AgentEvent{Type: evLLMStart, SessionId: child, TurnNumber: 1})
		_ = t.send(&agentsv1.AgentEvent{Type: evToolCallStart, SessionId: child, TurnNumber: 1, ToolCallId: "child_1", ToolName: "sandbox_grep", ToolArgs: `{"pattern":"AKIA[0-9A-Z]{16}","path":"."}`})
		_ = t.send(&agentsv1.AgentEvent{Type: evToolCallEnd, SessionId: child, TurnNumber: 1, ToolCallId: "child_1", ToolName: "sandbox_grep", ToolResult: "config/dev.env:3", ToolSuccess: true, ToolDurationMs: 220})
		_ = t.send(&agentsv1.AgentEvent{Type: evLLMChunk, SessionId: child, TurnNumber: 1, TextDelta: "Found one key in config/dev.env."})
		_ = t.send(&agentsv1.AgentEvent{Type: evTurnEnd, SessionId: child, TurnNumber: 1, FinishReason: "stop", PromptTokens: 5000, CompletionTokens: 40, TotalTokens: 5040})
		_ = t.send(&agentsv1.AgentEvent{Type: evSpawnEnd, PromptTokens: 5000, CompletionTokens: 40, TotalTokens: 5040})
		if err := t.toolEnd("call_spawn", toolSpawnAgent, "Found one key in config/dev.env.", true, 5300); err != nil {
			return err
		}
		return t.say("The audit found one hard-coded key, in config/dev.env line 3.")

	case has("slow"):
		for i := 0; i < 400; i++ {
			if err := t.say(fmt.Sprintf("Still working on step %d. ", i+1)); err != nil {
				return err
			}
			select {
			case <-time.After(20 * time.Millisecond):
			case <-t.stop:
				return errFakeStopped
			case <-t.ctx.Done():
				return t.ctx.Err()
			}
		}
		return nil

	case has("tool"):
		if err := t.say("Let me check."); err != nil {
			return err
		}
		if err := t.tool("call_1", "get_weather", `{"city":"Paris","units":"metric"}`, `{"temp_c": 18, "conditions": "cloudy"}`, true, 412); err != nil {
			return err
		}
		return t.say("It is 18°C and cloudy in Paris.")

	default:
		return t.say("You said: " + input)
	}
}
