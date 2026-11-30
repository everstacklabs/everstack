package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// approvalPolicy decides what happens when the runtime asks a human to
// approve tool calls.
type approvalPolicy int

const (
	approvalAsk approvalPolicy = iota
	approvalApprove
	approvalDeny
)

// runner drives a session: it runs turns, renders their events, answers
// approval and ask_user requests, and handles interrupts. It talks to the
// platform through runnerAPI and to the person through renderer and prompter,
// so the whole flow is testable without a server or a terminal.
type runner struct {
	api    runnerAPI
	out    renderer
	prompt prompter // nil when there is no terminal to ask on
	st     styler   // styles the prompts

	// interrupts delivers Ctrl-C (SIGINT) pressed while a turn is streaming.
	// Ctrl-C pressed inside a prompt arrives through the prompter instead.
	interrupts <-chan struct{}

	approval approvalPolicy
	// approvalImplicit means the policy was not chosen with --approval, so
	// an automatic denial deserves an explanation.
	approvalImplicit bool
	agent            *agentsv1.AgentDefinition
	session          *agentsv1.AgentSession
	resumed          bool
	turnsRun         int
	currentTools     []toolInspection
	lastTools        []toolInspection

	// stopGrace is how long to wait for an interrupted turn to wind down
	// before detaching from it.
	stopGrace time.Duration
	// pause sleeps between retries; tests replace it.
	pause func(time.Duration)
}

type toolInspection struct {
	ID       string
	Name     string
	Args     string
	Result   string
	Success  bool
	Duration int64
}

// turnResult is how one turn ended.
type turnResult struct {
	// AgentErr is the error the agent run reported (session.error).
	AgentErr string
	// Transport is a failure to start or keep the stream.
	Transport   error
	Interrupted bool
	Detached    bool
}

// failed reports whether the turn should count as an error for the exit code.
func (t turnResult) failed() bool {
	return t.AgentErr != "" || t.Transport != nil || t.Interrupted || t.Detached
}

// message is the error text for the turn, with a hint when one is known.
func (t turnResult) message() string {
	switch {
	case t.AgentErr != "":
		return withHint(t.AgentErr)
	case t.Transport != nil:
		return t.Transport.Error()
	case t.Detached:
		return "detached from the turn; it may still be running on the server"
	case t.Interrupted:
		return "interrupted"
	}
	return ""
}

// withHint appends what to do about the agent errors people hit most.
func withHint(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "model not found"), strings.Contains(lower, "no provider found"):
		return msg + "\nhint: run `evs providers add <name>` to configure a provider, check routes with `evs models list`, or change `model` in agent.yaml"
	case strings.Contains(lower, "provider misconfigured"), strings.Contains(lower, "api key"):
		return msg + "\nhint: fix the provider credentials in the dashboard, then run the agent again"
	}
	return msg
}

type promptKind int

const (
	promptApproval promptKind = iota
	promptQuestion
)

// openPrompt is a question to the person that is waiting for an answer while
// the stream keeps flowing.
type openPrompt struct {
	kind     promptKind
	id       string // review id or user input id
	question userQuestion
	cancel   context.CancelFunc
	done     chan struct{}
}

type promptAnswer struct {
	from *openPrompt
	key  rune
	line string
	err  error
}

// turnState is the bookkeeping for one running turn.
type turnState struct {
	res        turnResult
	ended      bool // session.end or session.error arrived
	textSeen   bool
	askArgs    string // arguments of the latest ask_user tool call
	prompt     *openPrompt
	queued     []*agentsv1.AgentEvent
	answers    chan promptAnswer
	post       chan func()
	interrupts int
	grace      <-chan time.Time
	cancel     context.CancelFunc
}

const (
	defaultStopGrace  = 15 * time.Second
	reviewRetries     = 8
	reviewRetryDelay  = 250 * time.Millisecond
	approvalKeyPrompt = "  Approve? [y] yes  [n] no  [a] always in this session "
	questionPrompt    = "  Answer › "
)

func (r *runner) sleep(d time.Duration) {
	if r.pause != nil {
		r.pause(d)
		return
	}
	time.Sleep(d)
}

// runTurn sends one message and follows the turn to its end.
func (r *runner) runTurn(ctx context.Context, input string) turnResult {
	r.drainInterrupts()
	r.currentTools = nil
	defer func() {
		r.lastTools = append(r.lastTools[:0], r.currentTools...)
	}()
	r.out.BeginTurn()

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	t := &turnState{
		answers: make(chan promptAnswer),
		post:    make(chan func(), 16),
		cancel:  cancel,
	}

	stream, err := r.api.RunTurn(streamCtx, r.session.GetId(), input)
	if err != nil {
		t.res.Transport = err
		r.out.EndTurn(turnOutcome{Err: t.res.message()})
		return t.res
	}
	defer stream.Close()

	events := make(chan *agentsv1.AgentEvent, 256)
	go func() {
		defer close(events)
		for stream.Receive() {
			select {
			case events <- stream.Msg():
			case <-streamCtx.Done():
				return
			}
		}
	}()

loop:
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				break loop
			}
			r.dispatch(streamCtx, t, ev)
		case ans := <-t.answers:
			r.handleAnswer(streamCtx, t, ans)
		case fn := <-t.post:
			fn()
		case <-r.interrupts:
			r.interrupt(streamCtx, t)
		case <-t.grace:
			t.grace = nil
			if !t.res.Detached {
				t.res.Detached = true
				r.out.Warn("the turn did not stop in time; detaching")
				cancel()
			}
		case <-ctx.Done():
			t.res.Detached = true
			cancel()
			break loop
		}
	}

	r.closePrompt(t)
	for _, ev := range t.queued {
		r.out.Event(ev)
	}
	t.queued = nil

	if !t.res.Detached {
		if err := stream.Err(); err != nil && !errors.Is(err, context.Canceled) {
			t.res.Transport = fmt.Errorf("lost the connection mid-turn: %w", mapRunnerError(err))
		} else if !t.ended {
			t.res.Transport = errors.New("the stream closed before the turn finished; the turn may still be running on the server")
		}
	}

	if !t.textSeen && !t.res.failed() {
		r.recoverText(ctx)
	}

	r.out.EndTurn(turnOutcome{
		Interrupted: t.res.Interrupted,
		Detached:    t.res.Detached,
		Err:         errorOnly(t.res),
	})
	r.turnsRun++
	return t.res
}

// errorOnly is the message for real failures; an interrupt the person asked
// for is not reported as an error.
func errorOnly(res turnResult) string {
	if res.AgentErr != "" || res.Transport != nil {
		return res.message()
	}
	return ""
}

// recoverText prints the assistant's reply from the stored turn when the
// stream carried no text, which happens when the model call did not stream.
func (r *runner) recoverText(ctx context.Context) {
	session, err := r.api.GetSession(ctx, r.session.GetId())
	if err != nil || session == nil {
		return
	}
	var last *agentsv1.AgentSessionTurn
	for _, turn := range session.GetTurns() {
		if last == nil || turn.GetTurnNumber() > last.GetTurnNumber() {
			last = turn
		}
	}
	if text := strings.TrimSpace(last.GetAssistantOutput()); text != "" {
		r.out.FallbackText(text + "\n")
	}
}

func (r *runner) drainInterrupts() {
	for {
		select {
		case <-r.interrupts:
		default:
			return
		}
	}
}

// dispatch renders an event and reacts to it. While a prompt is open the
// terminal belongs to the prompt, so events are held back until the prompt is
// answered or the event itself settles it.
func (r *runner) dispatch(ctx context.Context, t *turnState, ev *agentsv1.AgentEvent) {
	root := !isChildEvent(ev, r.session.GetId())
	terminal := root && (ev.GetType() == evSessionEnd || ev.GetType() == evSessionError)

	if t.prompt != nil {
		if !terminal && !settles(t.prompt, ev) {
			t.queued = append(t.queued, ev)
			return
		}
		r.closePrompt(t)
		r.flushQueued(ctx, t)
		r.dispatch(ctx, t, ev)
		return
	}

	switch ev.GetType() {
	case evLLMChunk:
		if root && ev.GetTextDelta() != "" {
			t.textSeen = true
		}
	case evToolCallStart:
		r.currentTools = append(r.currentTools, toolInspection{
			ID:   ev.GetToolCallId(),
			Name: ev.GetToolName(),
			Args: ev.GetToolArgs(),
		})
		if ev.GetToolName() == toolAskUser {
			t.askArgs = ev.GetToolArgs()
		}
	case evToolCallEnd, evToolCallError:
		for i := len(r.currentTools) - 1; i >= 0; i-- {
			if r.currentTools[i].ID == ev.GetToolCallId() {
				r.currentTools[i].Result = ev.GetToolResult()
				r.currentTools[i].Success = ev.GetToolSuccess()
				r.currentTools[i].Duration = ev.GetToolDurationMs()
				break
			}
		}
	case evSessionEnd:
		if root {
			t.ended = true
		}
	case evSessionError:
		if root {
			t.ended = true
			t.res.AgentErr = ev.GetError()
			if t.res.AgentErr == "" {
				t.res.AgentErr = "the agent run failed without an error message"
			}
		}
	}

	r.out.Event(ev)

	switch ev.GetType() {
	case evApprovalRequested:
		r.onApprovalRequested(ctx, t, ev)
	case evUserInputRequested:
		r.onUserInputRequested(ctx, t, ev)
	}
}

func (r *runner) flushQueued(ctx context.Context, t *turnState) {
	backlog := t.queued
	t.queued = nil
	for _, ev := range backlog {
		r.dispatch(ctx, t, ev)
	}
}

// settles reports whether ev resolves the open prompt from the server side:
// someone answered in the dashboard, it timed out, or the turn was stopped.
func settles(p *openPrompt, ev *agentsv1.AgentEvent) bool {
	switch p.kind {
	case promptApproval:
		kind := ev.GetType()
		return (kind == evApprovalResolved || kind == evApprovalCancelled) && ev.GetReviewId() == p.id
	case promptQuestion:
		kind := ev.GetType()
		return (kind == evUserInputReceived || kind == evUserInputCancelled) && ev.GetUserInputId() == p.id
	}
	return false
}

func (r *runner) onApprovalRequested(ctx context.Context, t *turnState, ev *agentsv1.AgentEvent) {
	req := approvalRequest{ReviewID: ev.GetReviewId()}
	for _, tc := range ev.GetPendingToolCalls() {
		req.Tools = append(req.Tools, pendingTool{Name: tc.GetToolName(), Args: tc.GetToolArgs()})
	}
	r.out.Approval(req)

	policy := r.approval
	if policy == approvalAsk && r.prompt == nil {
		policy = approvalDeny
	}
	switch policy {
	case approvalApprove:
		r.sendReview(ctx, t, req.ReviewID, true, "approved by the CLI approval policy")
	case approvalDeny:
		if r.approvalImplicit {
			r.out.Notice("denied automatically: there is no terminal to ask on. Pass --approval approve to allow tool calls.")
		}
		r.sendReview(ctx, t, req.ReviewID, false, "denied: the CLI session cannot ask for approval")
	default:
		r.openPrompt(ctx, t, &openPrompt{kind: promptApproval, id: req.ReviewID})
	}
}

func (r *runner) onUserInputRequested(ctx context.Context, t *turnState, ev *agentsv1.AgentEvent) {
	q := questionFromArgs(t.askArgs)
	q.InputID = ev.GetUserInputId()
	r.out.Question(q)
	if r.prompt == nil {
		// Nobody to ask. An empty answer makes the runtime tell the agent
		// to carry on with its best default instead of waiting minutes.
		r.out.Notice("no terminal to answer on; told the agent to continue without an answer")
		r.sendAnswer(ctx, t, q.InputID, "")
		return
	}
	r.openPrompt(ctx, t, &openPrompt{kind: promptQuestion, id: q.InputID, question: q})
}

func (r *runner) openPrompt(ctx context.Context, t *turnState, p *openPrompt) {
	pctx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.done = make(chan struct{})
	t.prompt = p
	r.out.Quiet()
	go func() {
		defer close(p.done)
		ans := promptAnswer{from: p}
		if p.kind == promptApproval {
			ans.key, ans.err = r.prompt.ReadKey(pctx, r.st.bold(approvalKeyPrompt), "yna")
		} else {
			ans.line, ans.err = r.prompt.ReadAnswer(pctx, r.st.bold(questionPrompt))
		}
		select {
		case t.answers <- ans:
		case <-pctx.Done():
		}
	}()
}

// closePrompt withdraws the open prompt and waits until the terminal is back
// in its normal mode.
func (r *runner) closePrompt(t *turnState) {
	if t.prompt == nil {
		return
	}
	t.prompt.cancel()
	<-t.prompt.done
	t.prompt = nil
}

func (r *runner) handleAnswer(ctx context.Context, t *turnState, ans promptAnswer) {
	if ans.from != t.prompt {
		return
	}
	p := t.prompt
	<-p.done
	p.cancel()
	t.prompt = nil

	switch {
	case errors.Is(ans.err, errPromptInterrupt):
		r.flushQueued(ctx, t)
		r.interrupt(ctx, t)
		return
	case ans.err != nil && !errors.Is(ans.err, io.EOF):
		if ctx.Err() == nil {
			r.out.Warn("could not read the answer: " + ans.err.Error())
		}
	case p.kind == promptApproval:
		switch ans.key {
		case 'a':
			r.approval = approvalApprove
			r.sendReview(ctx, t, p.id, true, "approved in the CLI")
		case 'y':
			r.sendReview(ctx, t, p.id, true, "approved in the CLI")
		default:
			r.sendReview(ctx, t, p.id, false, "denied in the CLI")
		}
	default:
		// Ctrl-D sends an empty answer: the agent is told to continue with
		// its best default.
		r.sendAnswer(ctx, t, p.id, resolveAnswer(p.question, ans.line))
	}
	r.flushQueued(ctx, t)
}

// sendReview submits an approval decision off the event loop. The runtime
// announces a review just before it stores it, so a fast answer can arrive
// first; that case is retried briefly.
func (r *runner) sendReview(ctx context.Context, t *turnState, reviewID string, approve bool, reason string) {
	go func() {
		var err error
		for attempt := 0; attempt < reviewRetries; attempt++ {
			err = r.api.SubmitReview(ctx, reviewID, approve, reason)
			if !errors.Is(err, errReviewNotPending) || ctx.Err() != nil {
				break
			}
			r.sleep(reviewRetryDelay)
		}
		if err == nil || ctx.Err() != nil {
			return
		}
		msg := "could not send the approval decision: " + err.Error()
		if errors.Is(err, errReviewNotPending) {
			msg = "the approval request is no longer pending (answered elsewhere, or it timed out)"
		}
		t.report(func() { r.out.Warn(msg) })
	}()
}

func (r *runner) sendAnswer(ctx context.Context, t *turnState, inputID, text string) {
	go func() {
		err := r.api.SubmitUserInput(ctx, r.session.GetId(), inputID, text)
		if err == nil || ctx.Err() != nil {
			return
		}
		t.report(func() { r.out.Warn("could not send the answer: " + err.Error()) })
	}()
}

// report hands fn to the event loop. It never blocks: once the turn is over
// nothing is listening and the message is dropped.
func (t *turnState) report(fn func()) {
	select {
	case t.post <- fn:
	default:
	}
}

// interrupt handles Ctrl-C during a turn. The first one asks the platform to
// stop the turn and keeps reading so the stop is visible; the second gives up
// waiting and detaches.
func (r *runner) interrupt(ctx context.Context, t *turnState) {
	r.closePrompt(t)
	r.flushQueued(ctx, t)
	t.interrupts++
	if t.interrupts > 1 {
		if !t.res.Detached {
			t.res.Detached = true
			r.out.Warn("detached; the turn may still be running on the server")
			t.cancel()
		}
		return
	}

	t.res.Interrupted = true
	r.out.Notice("Stopping the turn. Press Ctrl-C again to detach.")
	grace := r.stopGrace
	if grace <= 0 {
		grace = defaultStopGrace
	}
	t.grace = time.After(grace)

	sessionID := r.session.GetId()
	tenantID := r.session.GetTenantId()
	if tenantID == "" {
		tenantID = r.agent.GetTenantId()
	}
	go func() {
		// A turn interrupt must outlive this turn's context, which is
		// cancelled if the person detaches right after asking to stop.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restTimeout)
		defer cancel()
		if err := r.api.StopTurn(stopCtx, sessionID, tenantID); err != nil {
			t.report(func() {
				r.out.Warn("could not stop the turn on the server: " + err.Error())
			})
		}
	}()
}

// questionFromArgs rebuilds an ask_user question from the tool call's
// arguments. The user_input.requested event itself only carries the id.
func questionFromArgs(raw string) userQuestion {
	args := parseToolArgs(raw)
	q := userQuestion{InputType: "text"}
	if args == nil {
		return q
	}
	q.Question, _ = args["question"].(string)
	q.Question = strings.TrimSpace(q.Question)
	if t, _ := args["input_type"].(string); t == "single_select" || t == "multi_select" {
		q.InputType = t
	}
	if options, ok := args["options"].([]any); ok {
		for _, item := range options {
			switch v := item.(type) {
			case string:
				if label := strings.TrimSpace(v); label != "" {
					q.Options = append(q.Options, questionOption{Label: label})
				}
			case map[string]any:
				label, _ := v["label"].(string)
				if label = strings.TrimSpace(label); label == "" {
					continue
				}
				description, _ := v["description"].(string)
				q.Options = append(q.Options, questionOption{Label: label, Description: strings.TrimSpace(description)})
			}
		}
	}
	if q.InputType == "text" && len(q.Options) > 0 {
		q.InputType = "single_select"
	}
	return q
}

// resolveAnswer turns what the person typed into the answer text. Option
// numbers ("2" or "1, 3") become the option labels joined with ", ", the
// format the dashboard sends; anything else is sent as typed.
func resolveAnswer(q userQuestion, line string) string {
	line = strings.TrimSpace(line)
	if line == "" || len(q.Options) == 0 {
		return line
	}
	fields := strings.FieldsFunc(line, func(c rune) bool { return c == ',' || c == ' ' })
	labels := make([]string, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > len(q.Options) {
			return line
		}
		labels = append(labels, q.Options[n-1].Label)
	}
	if q.InputType != "multi_select" && len(labels) > 1 {
		return line
	}
	return strings.Join(labels, ", ")
}

// ---- interactive session ----

const mainPrompt = "› "

// interactive runs the conversation loop until the person leaves.
func (r *runner) interactive(ctx context.Context) error {
	for {
		line, err := r.prompt.ReadLine(ctx, r.st.bold(r.st.cyan(mainPrompt)))
		switch {
		case err == nil:
		case errors.Is(err, io.EOF), errors.Is(err, errPromptInterrupt), ctx.Err() != nil:
			r.goodbye()
			return nil
		default:
			return err
		}

		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/") && !strings.Contains(line, "\n") {
			if quit := r.command(ctx, line); quit {
				r.goodbye()
				return nil
			}
			continue
		}

		res := r.runTurn(ctx, line)
		if ctx.Err() != nil {
			r.goodbye()
			return nil
		}
		if res.Transport != nil && strings.Contains(res.Transport.Error(), "start a new one") {
			r.out.Notice("/new starts a fresh session with this agent")
		}
	}
}

// goodbye prints how to come back to this conversation.
func (r *runner) goodbye() {
	if r.turnsRun == 0 && !r.resumed {
		return
	}
	r.out.Notice("Resume this session with: " + resumeCommand(r.agent.GetName(), r.session.GetId()))
}

func resumeCommand(agentName, sessionID string) string {
	if strings.ContainsAny(agentName, " \t'\"$`\\!*?&|;<>()[]{}") || agentName == "" {
		agentName = "'" + strings.ReplaceAll(agentName, "'", `'\''`) + "'"
	}
	return "evs agents run " + agentName + " --session " + sessionID
}

// command runs a slash command and reports whether to leave the session.
func (r *runner) command(ctx context.Context, line string) (quit bool) {
	fields := strings.Fields(line)
	if fields[0] == "/exit" || fields[0] == "/quit" {
		return true
	}
	r.out.Spacer()
	defer r.out.Spacer()
	switch fields[0] {
	case "/help":
		r.out.Notice("/new            start a fresh session with this agent")
		r.out.Notice("/sessions       list this agent's recent sessions")
		r.out.Notice("/resume <id>    switch to another session")
		r.out.Notice("/tools          inspect tool calls from the last turn")
		r.out.Notice("/exit           leave (Ctrl-D works too)")
		r.out.Notice("Ctrl-C stops the running turn. Paste multi-line text freely; Enter sends.")
	case "/new":
		session, err := r.api.CreateSession(ctx, r.agent.GetId())
		if err != nil {
			r.out.Error("could not start a session: " + err.Error())
			return false
		}
		r.session, r.resumed, r.turnsRun = session, false, 0
		r.out.Header(r.header(true))
	case "/sessions":
		sessions, _, err := r.api.ListSessions(ctx, r.agent.GetId(), 10)
		if err != nil {
			r.out.Error("could not list sessions: " + err.Error())
			return false
		}
		if len(sessions) == 0 {
			r.out.Notice("no sessions yet")
		}
		now := time.Now()
		for _, s := range sessions {
			marker := "  "
			if s.GetId() == r.session.GetId() {
				marker = "* "
			}
			line := fmt.Sprintf("%s%s  %-17s  %-8s  %s", marker, s.GetId(), sessionStatusText(s.GetStatus()),
				relativeTime(s.GetUpdatedAt().AsTime(), now), truncate(oneLine(s.GetSummary()), 40, "…"))
			r.out.Notice(strings.TrimRight(line, " "))
		}
	case "/resume":
		if len(fields) != 2 {
			r.out.Notice("usage: /resume <session-id>   (/sessions lists them)")
			return false
		}
		session, err := loadSession(ctx, r.api, r.agent, fields[1])
		if err != nil {
			r.out.Error(err.Error())
			return false
		}
		r.session, r.resumed, r.turnsRun = session, true, 0
		r.out.Header(r.header(true))
	case "/tools":
		if len(r.lastTools) == 0 {
			r.out.Notice("the last turn did not call any tools")
			return false
		}
		for i, tool := range r.lastTools {
			status := "failed"
			if tool.Success {
				status = "succeeded"
			}
			r.out.Notice(fmt.Sprintf("tool %d: %s (%s, %s)", i+1, tool.Name, status, formatDuration(tool.Duration)))
			r.out.Notice("arguments: " + tool.Args)
			r.out.Notice("result: " + tool.Result)
		}
	default:
		r.out.Notice("unknown command " + fields[0] + "; /help lists commands")
	}
	return false
}

// header describes the current session for the renderer.
func (r *runner) header(interactive bool) sessionHeader {
	h := sessionHeader{
		AgentName:   r.agent.GetName(),
		Model:       r.agent.GetModel(),
		SessionID:   r.session.GetId(),
		Interactive: interactive,
		Resumed:     r.resumed,
		TurnCount:   int(r.session.GetTurnCount()),
	}
	if r.resumed {
		var last *agentsv1.AgentSessionTurn
		for _, turn := range r.session.GetTurns() {
			if last == nil || turn.GetTurnNumber() > last.GetTurnNumber() {
				last = turn
			}
		}
		h.LastUser = last.GetUserInput()
		h.LastAssistant = last.GetAssistantOutput()
		if n := len(r.session.GetTurns()); n > h.TurnCount {
			h.TurnCount = n
		}
	}
	return h
}

// loadSession fetches a session to continue and checks that it can be.
func loadSession(ctx context.Context, api runnerAPI, agent *agentsv1.AgentDefinition, id string) (*agentsv1.AgentSession, error) {
	if !looksLikeUUID(id) {
		return nil, fmt.Errorf("%q is not a session id; list sessions with `evs agents sessions list %s`", id, agent.GetName())
	}
	session, err := api.GetSession(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("could not load session %s: %w", id, err)
	}
	if session == nil || session.GetId() == "" {
		return nil, fmt.Errorf("session %s was not found", id)
	}
	if session.GetAgentId() != agent.GetId() {
		return nil, fmt.Errorf("session %s belongs to a different agent, not %q", id, agent.GetName())
	}
	if session.GetStatus() == agentsv1.SessionStatus_SESSION_STATUS_CANCELLED {
		return nil, fmt.Errorf("session %s was cancelled and cannot be continued; start a new one", id)
	}
	return session, nil
}

func sessionStatusText(status agentsv1.SessionStatus) string {
	switch status {
	case agentsv1.SessionStatus_SESSION_STATUS_UNSPECIFIED:
		return "unknown"
	case agentsv1.SessionStatus_SESSION_STATUS_CREATED:
		return "created"
	case agentsv1.SessionStatus_SESSION_STATUS_RUNNING:
		return "running"
	case agentsv1.SessionStatus_SESSION_STATUS_WAITING_FOR_INPUT:
		return "waiting_for_input"
	case agentsv1.SessionStatus_SESSION_STATUS_WAITING_FOR_APPROVAL:
		return "waiting_for_approval"
	case agentsv1.SessionStatus_SESSION_STATUS_COMPLETED:
		return "completed"
	case agentsv1.SessionStatus_SESSION_STATUS_FAILED:
		return "failed"
	case agentsv1.SessionStatus_SESSION_STATUS_CANCELLED:
		return "cancelled"
	case agentsv1.SessionStatus_SESSION_STATUS_HIBERNATED:
		return "hibernated"
	default:
		return "unknown"
	}
}
