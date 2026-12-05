package agents

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// renderer turns a run into output. The driver feeds it stream events and the
// few things the CLI itself has to say; it never talks to the network, so it
// can be tested by replaying events into a buffer.
type renderer interface {
	Header(h sessionHeader)
	BeginTurn()
	Event(ev *agentsv1.AgentEvent)
	// Approval and Question draw the card for a human-in-the-loop request.
	// The driver asks for the answer separately.
	Approval(req approvalRequest)
	Question(q userQuestion)
	// FallbackText prints assistant text recovered after a stream that
	// carried none.
	FallbackText(text string)
	EndTurn(out turnOutcome)
	Notice(msg string)
	Warn(msg string)
	Error(msg string)
	// Quiet removes any live status line so the terminal can be handed to a
	// prompt.
	Quiet()
	// Spacer separates blocks of CLI output (slash command results) from
	// the prompts around them.
	Spacer()
}

type sessionHeader struct {
	AgentName   string
	Model       string
	SessionID   string
	Interactive bool
	Resumed     bool
	TurnCount   int
	// LastUser and LastAssistant recap the latest exchange of a resumed
	// session.
	LastUser      string
	LastAssistant string
}

type turnOutcome struct {
	Interrupted bool
	Detached    bool
	// Err is the agent or transport error that ended the turn, if any.
	Err string
}

type pendingTool struct {
	Name string
	Args string
}

type approvalRequest struct {
	ReviewID string
	Tools    []pendingTool
}

type questionOption struct {
	Label       string
	Description string
}

type userQuestion struct {
	InputID   string
	Question  string
	InputType string // text, single_select or multi_select
	Options   []questionOption
}

// humanConfig describes where human-readable output goes and how rich it may
// be.
type humanConfig struct {
	// Text receives assistant text only. UI receives everything else.
	Text io.Writer
	UI   io.Writer
	// Shared means Text and UI are the same terminal, so the renderer has
	// to manage line breaks and spacing between the two.
	Shared bool
	// Fancy means UI is a terminal: glyphs, indentation and a live status
	// line. Without it, UI gets plain `[tag] message` lines.
	Fancy bool
	Color bool
	// Interactive means errors are printed inline because the session
	// continues; otherwise the command reports the error when it exits.
	Interactive bool
	// Live animates the status line on a timer. Tests leave it off.
	Live  bool
	Width func() int
	Now   func() time.Time
}

type blockKind int

const (
	blockStart  blockKind = iota // nothing printed yet, no spacing owed
	blockGap                     // a blank line is owed before the next block
	blockText                    // assistant text
	blockChrome                  // tool lines, notices, footers
)

type toolState struct {
	name  string
	args  string
	child bool
}

type usageTotals struct {
	prompt, completion, total int64
}

type humanRenderer struct {
	mu  sync.Mutex
	cfg humanConfig
	st  styler

	root string // root session id; other ids are sub-agents

	textMidLine bool
	block       blockKind

	// Per-turn state.
	turnStart  time.Time
	tools      map[string]*toolState
	lastTool   string // tool whose start line is the most recent output
	running    []string
	toolCount  int
	labelCount map[string]int // how many calls each tool label had this turn
	usage      usageTotals
	finish     string
	terminated bool
	llmErr     string

	// Live status line.
	status      string
	statusSince time.Time
	statusDrawn bool
	frame       int
	stop        chan struct{}
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func newHumanRenderer(cfg humanConfig) *humanRenderer {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Width == nil {
		cfg.Width = func() int { return 0 }
	}
	r := &humanRenderer{
		cfg:   cfg,
		st:    styler{color: cfg.Color},
		tools: map[string]*toolState{},
		stop:  make(chan struct{}),
	}
	if cfg.Fancy && cfg.Live {
		go r.animate()
	}
	return r
}

// Close stops the status animation and clears the status line.
func (r *humanRenderer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.stop:
	default:
		close(r.stop)
	}
	r.setStatus("")
}

func (r *humanRenderer) animate() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.tick()
		}
	}
}

// tick advances the spinner by one frame.
func (r *humanRenderer) tick() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == "" {
		return
	}
	r.frame++
	r.drawStatus()
}

func (r *humanRenderer) ellipsis() string {
	if r.cfg.Fancy {
		return "…"
	}
	return "..."
}

func (r *humanRenderer) width() int {
	if w := r.cfg.Width(); w >= 40 {
		return w
	}
	return 100
}

// ---- low-level output; callers hold r.mu ----

func (r *humanRenderer) clearStatus() {
	if r.statusDrawn {
		io.WriteString(r.cfg.UI, "\r\x1b[2K")
		r.statusDrawn = false
	}
}

func (r *humanRenderer) setStatus(s string) {
	if !r.cfg.Fancy || s == r.status {
		return
	}
	r.status = s
	r.statusSince = r.cfg.Now()
	if s == "" {
		r.clearStatus()
		return
	}
	r.drawStatus()
}

func (r *humanRenderer) drawStatus() {
	if r.status == "" || !r.cfg.Fancy {
		return
	}
	// The status line owns a whole row; never draw it over half-written text.
	if r.cfg.Shared && r.textMidLine {
		return
	}
	text := r.status + "…"
	if elapsed := r.cfg.Now().Sub(r.statusSince); elapsed >= time.Second {
		text += " " + formatDuration(elapsed.Truncate(time.Second).Milliseconds())
	}
	text = truncate(text, r.width()-4, "…")
	frame := spinnerFrames[r.frame%len(spinnerFrames)]
	io.WriteString(r.cfg.UI, "\r\x1b[2K"+r.st.cyan(frame)+" "+r.st.dim(text))
	r.statusDrawn = true
}

// endTextLine finishes a half-written line of assistant text so the next
// thing printed starts on its own row.
func (r *humanRenderer) endTextLine() {
	if r.textMidLine {
		io.WriteString(r.cfg.Text, "\n")
		r.textMidLine = false
	}
}

// chrome prints one line of non-assistant output.
func (r *humanRenderer) chrome(line string) {
	r.clearStatus()
	r.endTextLine()
	if r.cfg.Fancy && (r.block == blockGap || (r.block == blockText && r.cfg.Shared)) {
		fmt.Fprintln(r.cfg.UI)
	}
	fmt.Fprintln(r.cfg.UI, line)
	r.block = blockChrome
	r.lastTool = ""
}

func (r *humanRenderer) writeText(s string) {
	if s == "" {
		return
	}
	r.clearStatus()
	if r.cfg.Shared && (r.block == blockGap || r.block == blockChrome) {
		fmt.Fprintln(r.cfg.UI)
	}
	io.WriteString(r.cfg.Text, s)
	r.textMidLine = !strings.HasSuffix(s, "\n")
	r.block = blockText
	r.lastTool = ""
}

func (r *humanRenderer) info(msg string) {
	if r.cfg.Fancy {
		r.chrome("  " + r.st.dim(msg))
		return
	}
	r.chrome("[info] " + msg)
}

func (r *humanRenderer) warn(msg string) {
	if r.cfg.Fancy {
		r.chrome("  " + r.st.yellow("! "+msg))
		return
	}
	r.chrome("[warn] " + msg)
}

// fail prints an error. Lines after the first (a hint, for example) are
// indented under it.
func (r *humanRenderer) fail(msg string) {
	lines := strings.Split(strings.TrimSpace(msg), "\n")
	for i, line := range lines {
		switch {
		case !r.cfg.Fancy && i == 0:
			r.chrome("[error] " + line)
		case !r.cfg.Fancy:
			r.chrome("[error]   " + line)
		case i == 0:
			r.chrome("  " + r.st.red("✗ "+line))
		default:
			r.chrome("    " + r.st.dim(line))
		}
	}
}

// ---- renderer interface ----

func (r *humanRenderer) Header(h sessionHeader) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.root = h.SessionID
	r.clearStatus()
	r.endTextLine()

	if !r.cfg.Fancy {
		line := "[session] " + h.SessionID + " agent=" + h.AgentName
		if h.Model != "" {
			line += " model=" + h.Model
		}
		if h.Resumed {
			line += fmt.Sprintf(" resumed turns=%d", h.TurnCount)
		}
		fmt.Fprintln(r.cfg.UI, line)
		r.block = blockStart
		return
	}

	sep := r.st.dim(" · ")
	title := r.st.bold(h.AgentName)
	if h.Model != "" {
		title += sep + r.st.dim(h.Model)
	}
	session := "session " + h.SessionID
	if h.Resumed {
		session += " · resumed, " + plural(h.TurnCount, "turn")
	}
	if !h.Interactive {
		fmt.Fprintln(r.cfg.UI, title+sep+r.st.dim(session))
		r.block = blockGap
		return
	}

	fmt.Fprintln(r.cfg.UI, title)
	fmt.Fprintln(r.cfg.UI, r.st.dim(session))
	fmt.Fprintln(r.cfg.UI, r.st.dim("/help for commands · Ctrl-C stops a turn · Ctrl-D exits"))
	if h.Resumed && (h.LastUser != "" || h.LastAssistant != "") {
		fmt.Fprintln(r.cfg.UI)
		max := r.width() - 4
		if h.LastUser != "" {
			fmt.Fprintln(r.cfg.UI, r.st.dim("  › "+truncate(oneLine(h.LastUser), max-2, "…")))
		}
		if h.LastAssistant != "" {
			fmt.Fprintln(r.cfg.UI, r.st.dim("  "+truncate(oneLine(h.LastAssistant), max, "…")))
		}
	}
	fmt.Fprintln(r.cfg.UI)
	r.block = blockStart
}

func (r *humanRenderer) BeginTurn() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.turnStart = r.cfg.Now()
	r.tools = map[string]*toolState{}
	r.running = nil
	r.lastTool = ""
	r.toolCount = 0
	r.labelCount = map[string]int{}
	r.usage = usageTotals{}
	r.finish = ""
	r.terminated = false
	r.llmErr = ""
	if r.block != blockStart || r.cfg.Interactive {
		r.block = blockGap
	}
	r.setStatus("Thinking")
}

func (r *humanRenderer) Event(ev *agentsv1.AgentEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()

	child := isChildEvent(ev, r.root)
	kind := ev.GetType()
	if kind != evSessionError && kind != evLLMEnd {
		r.flushLLMErr()
	}

	switch kind {
	case evTurnStart, evLLMStart:
		if !child {
			r.setStatus(r.idleStatus())
		}
	case evLLMChunk:
		if !child && ev.GetTextDelta() != "" {
			r.setStatus("")
			r.writeText(ev.GetTextDelta())
		}
	case evLLMEnd:
		// An error here is either a retry notice or the cause of the
		// session.error that follows. Hold it until the next event shows
		// which, so the same failure is not printed twice.
		if !child && ev.GetError() != "" {
			r.flushLLMErr()
			r.llmErr = ev.GetError()
		}
	case evToolCallStart:
		r.toolStart(ev, child)
	case evToolCallEnd, evToolCallError:
		r.toolEnd(ev, child)
	case evTurnEnd:
		if !child {
			r.usage.prompt += int64(ev.GetPromptTokens())
			r.usage.completion += int64(ev.GetCompletionTokens())
			r.usage.total += int64(ev.GetTotalTokens())
			if ev.GetFinishReason() != "" {
				r.finish = ev.GetFinishReason()
			}
		}
	case evSessionEnd:
		if !child && r.finish == "" {
			r.finish = ev.GetFinishReason()
		}
	case evSessionError:
		if !child {
			if r.llmErr != "" && !strings.Contains(ev.GetError(), r.llmErr) {
				r.flushLLMErr()
			}
			r.llmErr = ""
			r.finish = "error"
		}
	case evTermination:
		if !child {
			r.terminated = true
			if reason := ev.GetFinishReason(); reason != "interrupted" && reason != "cancelled" {
				r.warn(terminationText(reason))
			}
		}
	case evApprovalResolved:
		r.approvalResolved(ev.GetApprovalAction())
	case evApprovalCancelled:
		if r.cfg.Fancy {
			r.chrome("    " + r.st.dim("approval request cancelled"))
		} else {
			r.chrome("[approval] cancelled")
		}
	case evUserInputCancelled:
		if r.cfg.Fancy {
			r.chrome("    " + r.st.dim("question cancelled"))
		} else {
			r.chrome("[question] cancelled")
		}
	case evSpawnStart:
		r.setStatus("Sub-agent working")
	case evSpawnEnd:
		r.setStatus(r.idleStatus())
	case evSpawnError:
		if ev.GetError() != "" {
			r.warn("sub-agent failed: " + oneLine(ev.GetError()))
		}
		r.setStatus(r.idleStatus())
	case evSandboxCreate:
		r.setStatus("Starting sandbox")
	case evSandboxReady:
		r.setStatus(r.idleStatus())
	case evSandboxError:
		if ev.GetError() != "" {
			r.warn("sandbox: " + oneLine(ev.GetError()))
		}
	case evFallbackTriggered:
		if ev.GetFallbackToModel() != "" {
			r.info(fmt.Sprintf("%s failed, falling back to %s", orUnknown(ev.GetFallbackFromModel(), "the model"), ev.GetFallbackToModel()))
		}
	case evFallbackFailed:
		r.warn("model fallback failed" + suffixIf(": ", oneLine(ev.GetError())))
	case evCompactionApplied:
		r.info("earlier conversation compacted to fit the model's context")
	}
}

func orUnknown(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func suffixIf(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func (r *humanRenderer) flushLLMErr() {
	if r.llmErr == "" {
		return
	}
	msg := r.llmErr
	r.llmErr = ""
	r.warn(oneLine(msg))
}

// idleStatus is the status line text when nothing more specific applies.
func (r *humanRenderer) idleStatus() string {
	switch len(r.running) {
	case 0:
		return "Thinking"
	case 1:
		return "Running " + r.running[0]
	default:
		return fmt.Sprintf("Running %d tools", len(r.running))
	}
}

func terminationText(reason string) string {
	switch reason {
	case "timeout":
		return "stopped: the turn timed out"
	case "max_tool_calls":
		return "stopped: reached the tool call limit for one turn"
	case "token_budget_exhausted":
		return "stopped: the token budget for this turn is used up"
	case "":
		return "stopped early"
	default:
		return "stopped: " + strings.ReplaceAll(reason, "_", " ")
	}
}

// toolLabel is the name shown for a tool call, and its argument summary.
func (r *humanRenderer) toolLabel(name, args string) (string, string) {
	switch name {
	case toolSpawnAgent:
		if task, ok := parseToolArgs(args)["task"].(string); ok && task != "" {
			return "sub-agent", oneLine(task)
		}
		return "sub-agent", compactArgs(args, r.ellipsis())
	case toolParallelTasks:
		if tasks, ok := parseToolArgs(args)["tasks"].([]any); ok {
			return "sub-agents", plural(len(tasks), "parallel task")
		}
	}
	return name, compactArgs(args, r.ellipsis())
}

func (r *humanRenderer) toolStart(ev *agentsv1.AgentEvent, child bool) {
	name := ev.GetToolName()
	if name == toolAskUser {
		return // shown as a question when the runtime asks for the answer
	}
	id := ev.GetToolCallId()
	r.tools[id] = &toolState{name: name, args: ev.GetToolArgs(), child: child}
	if child {
		r.setStatus("Sub-agent: running " + name)
		return
	}
	r.toolCount++
	label, args := r.toolLabel(name, ev.GetToolArgs())
	if r.labelCount == nil {
		r.labelCount = map[string]int{}
	}
	r.labelCount[label]++
	if r.cfg.Fancy {
		line := "  " + r.st.cyan("●") + " " + r.st.bold(label)
		if room := r.width() - 6 - utf8.RuneCountInString(label); args != "" && room > 8 {
			line += "  " + r.st.dim(truncate(args, room, "…"))
		}
		r.chrome(line)
	} else {
		r.chrome(strings.TrimRight("[tool] "+name+" "+truncate(oneLine(ev.GetToolArgs()), 400, "..."), " "))
	}
	r.lastTool = id
	r.running = append(r.running, label)
	r.setStatus(r.idleStatus())
}

func (r *humanRenderer) toolEnd(ev *agentsv1.AgentEvent, child bool) {
	name := ev.GetToolName()
	id := ev.GetToolCallId()
	state := r.tools[id]
	delete(r.tools, id)
	if state != nil {
		name = state.name
		child = state.child
	}
	if name == toolAskUser {
		return
	}

	ok := ev.GetType() == evToolCallEnd && ev.GetToolSuccess()
	duration := ""
	if ms := ev.GetToolDurationMs(); ms > 0 {
		duration = formatDuration(ms)
	}
	detail := oneLine(ev.GetToolResult())
	if !ok {
		if e := oneLine(ev.GetError()); e != "" {
			detail = e
		}
	}

	args := ""
	if state != nil {
		args = state.args
	}
	label, argSummary := r.toolLabel(name, args)

	if child {
		if r.cfg.Fancy {
			line := "    " + r.st.dim("│") + " " + r.mark(ok) + " " + name
			rest := strings.TrimSpace(duration + "  " + argSummary)
			if !ok && detail != "" {
				rest = strings.TrimSpace(duration + "  " + detail)
			}
			if room := r.width() - 10 - utf8.RuneCountInString(name); rest != "" && room > 8 {
				line += " " + r.st.dim(truncate(rest, room, "…"))
			}
			r.chrome(line)
		} else {
			r.chrome("[sub-agent] " + plainToolResult(name, ok, duration, detail))
		}
		r.setStatus("Sub-agent working")
		return
	}

	adjacent := r.lastTool == id && id != ""
	if r.cfg.Fancy {
		line := "    " + r.mark(ok) + " "
		used := 6
		if !adjacent {
			line += label + " "
			used += utf8.RuneCountInString(label) + 1
			// Several calls to the same tool: say which one this is.
			if r.labelCount[label] > 1 && argSummary != "" {
				which := truncate(argSummary, 44, "…")
				line += r.st.dim("("+which+")") + " "
				used += utf8.RuneCountInString(which) + 3
			}
		}
		rest := strings.TrimSpace(duration + "  " + detail)
		if rest == "" {
			rest = map[bool]string{true: "done", false: "failed"}[ok]
		}
		line += r.st.dim(truncate(rest, r.width()-used-1, "…"))
		r.chrome(line)
	} else {
		r.chrome("[tool] " + plainToolResult(name, ok, duration, detail))
	}

	for i, running := range r.running {
		if running == label {
			r.running = append(r.running[:i], r.running[i+1:]...)
			break
		}
	}
	r.setStatus(r.idleStatus())
}

func (r *humanRenderer) mark(ok bool) string {
	if ok {
		return r.st.green("✓")
	}
	return r.st.red("✗")
}

// plainToolResult is the pipe-friendly result line: `name ok 412ms`, or
// `name failed 412ms: reason`. Successful results are not echoed; scripts
// that need them should read --json.
func plainToolResult(name string, ok bool, duration, detail string) string {
	out := name
	if ok {
		out += " ok"
	} else {
		out += " failed"
	}
	if duration != "" {
		out += " " + duration
	}
	if !ok && detail != "" {
		out += ": " + truncate(detail, 400, "...")
	}
	return out
}

func (r *humanRenderer) approvalResolved(action string) {
	approved := action == "approve" || action == "approved"
	word := "denied"
	if approved {
		word = "approved"
	}
	if r.cfg.Fancy {
		r.chrome("    " + r.mark(approved) + " " + r.st.dim(word))
		return
	}
	r.chrome("[approval] " + word)
}

func (r *humanRenderer) Approval(req approvalRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStatus("")
	if !r.cfg.Fancy {
		for _, t := range req.Tools {
			r.chrome(strings.TrimRight(fmt.Sprintf("[approval] review=%s tool=%s %s", req.ReviewID, t.Name, truncate(oneLine(t.Args), 400, "...")), " "))
		}
		return
	}
	r.chrome("  " + r.st.yellow(r.st.bold("! Approval needed")))
	for _, t := range req.Tools {
		label, args := r.toolLabel(t.Name, t.Args)
		line := "    " + r.st.bold(label)
		if room := r.width() - 6 - utf8.RuneCountInString(label); args != "" && room > 8 {
			line += "  " + r.st.dim(truncate(args, room, "…"))
		}
		r.chrome(line)
	}
}

func (r *humanRenderer) Question(q userQuestion) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStatus("")
	question := q.Question
	if question == "" {
		question = "The agent is asking for your input."
	}
	if !r.cfg.Fancy {
		r.chrome("[question] " + oneLine(question))
		for i, o := range q.Options {
			r.chrome(fmt.Sprintf("[question] %d. %s", i+1, o.Label))
		}
		return
	}
	r.chrome("  " + r.st.cyan("?") + " " + r.st.bold(question))
	for i, o := range q.Options {
		line := fmt.Sprintf("    %d. %s", i+1, o.Label)
		if o.Description != "" {
			line += "  " + r.st.dim(truncate(oneLine(o.Description), r.width()-10-utf8.RuneCountInString(o.Label), "…"))
		}
		r.chrome(line)
	}
}

func (r *humanRenderer) FallbackText(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStatus("")
	r.writeText(text)
}

func (r *humanRenderer) EndTurn(out turnOutcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStatus("")
	r.flushLLMErr()
	r.endTextLine()

	if out.Err != "" && r.cfg.Interactive {
		r.fail(out.Err)
	}

	elapsed := r.cfg.Now().Sub(r.turnStart).Milliseconds()
	abnormal := ""
	switch r.finish {
	case "", "stop", "end_turn", "completed", "error", "interrupted", "cancelled":
	default:
		if !r.terminated {
			abnormal = r.finish
		}
	}

	if r.cfg.Fancy {
		var parts []string
		switch {
		case out.Detached:
			parts = append(parts, "detached")
		case out.Interrupted:
			parts = append(parts, "interrupted")
		}
		if r.toolCount > 0 {
			parts = append(parts, plural(r.toolCount, "tool"))
		}
		parts = append(parts, formatDuration(elapsed))
		if r.usage.total > 0 {
			parts = append(parts, fmt.Sprintf("%s in / %s out tokens", formatCount(r.usage.prompt), formatCount(r.usage.completion)))
		}
		if abnormal != "" {
			parts = append(parts, "finish: "+abnormal)
		}
		r.chrome("  " + r.st.dim(strings.Join(parts, " · ")))
		if r.cfg.Interactive {
			fmt.Fprintln(r.cfg.UI)
		}
	} else {
		switch {
		case out.Detached:
			r.chrome("[detached]")
		case out.Interrupted:
			r.chrome("[interrupted]")
		}
		if r.usage.total > 0 {
			r.chrome(fmt.Sprintf("[usage] prompt_tokens=%d completion_tokens=%d total_tokens=%d", r.usage.prompt, r.usage.completion, r.usage.total))
		}
		if abnormal != "" {
			r.chrome("[finish] " + abnormal)
		}
	}
	r.block = blockStart
	r.tools = map[string]*toolState{}
	r.running = nil
}

func (r *humanRenderer) Notice(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.info(msg)
}

func (r *humanRenderer) Warn(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.warn(msg)
}

func (r *humanRenderer) Error(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail(msg)
}

func (r *humanRenderer) Quiet() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStatus("")
}

func (r *humanRenderer) Spacer() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.cfg.Fancy {
		return
	}
	r.clearStatus()
	r.endTextLine()
	fmt.Fprintln(r.cfg.UI)
	r.block = blockStart
}
