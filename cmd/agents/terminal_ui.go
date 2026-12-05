package agents

import (
	"context"
	"errors"
	"io"
	"os"

	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// TerminalUI exposes the agent runner's line editor and renderer to other
// interactive CLI commands so terminal conversations stay consistent.
type TerminalUI struct {
	prompt prompter
	render *humanRenderer
	style  styler
}

// ReplyStats describes the metadata shown after a streamed reply.
type ReplyStats struct {
	PromptTokens     int32
	CompletionTokens int32
	TotalTokens      int32
}

// NewTerminalUI creates an interactive terminal UI using the same editor and
// renderer as `evs agents run`.
func NewTerminalUI(in *os.File, out io.Writer, noColor bool) *TerminalUI {
	fancy := isTerminal(out)
	color := fancy && !noColor
	render := newHumanRenderer(humanConfig{
		Text:        ansiWriter(out, fancy),
		UI:          ansiWriter(out, fancy),
		Shared:      true,
		Fancy:       fancy,
		Color:       color,
		Interactive: true,
		Live:        fancy,
		Width:       terminalWidth(out),
	})
	return &TerminalUI{
		prompt: newTermPrompter(in, ansiWriter(out, fancy), terminalWidth(out)),
		render: render,
		style:  styler{color: color},
	}
}

func (u *TerminalUI) Close() { u.render.Close() }

func (u *TerminalUI) Header(title, model string) {
	u.render.Header(sessionHeader{AgentName: title, Model: model, SessionID: "playground", Interactive: true})
}

func (u *TerminalUI) ReadLine(ctx context.Context) (string, error) {
	line, err := u.prompt.ReadLine(ctx, u.style.bold(u.style.cyan(mainPrompt)))
	if errors.Is(err, errPromptInterrupt) {
		return "", io.EOF
	}
	return line, err
}

func (u *TerminalUI) BeginReply() { u.render.BeginTurn() }

func (u *TerminalUI) WriteReply(text string) {
	u.render.Event(&agentsv1.AgentEvent{Type: evLLMChunk, TextDelta: text})
}

func (u *TerminalUI) EndReply(stats ReplyStats, interrupted bool, errText string) {
	u.render.Event(&agentsv1.AgentEvent{
		Type:             evLLMEnd,
		PromptTokens:     stats.PromptTokens,
		CompletionTokens: stats.CompletionTokens,
		TotalTokens:      stats.TotalTokens,
	})
	u.render.EndTurn(turnOutcome{Interrupted: interrupted, Err: errText})
}

func (u *TerminalUI) Notice(text string) { u.render.Notice(text) }
func (u *TerminalUI) Error(text string)  { u.render.Error(text) }
func (u *TerminalUI) Spacer()            { u.render.Spacer() }
