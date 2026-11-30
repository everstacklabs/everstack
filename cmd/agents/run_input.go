package agents

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

// prompter asks the person at the terminal for input. The driver only sees
// this interface, so tests can script the answers.
type prompter interface {
	// ReadLine reads one line with editing and history. It returns io.EOF
	// for Ctrl-D on an empty line and errPromptInterrupt for Ctrl-C on an
	// empty line.
	ReadLine(ctx context.Context, prompt string) (string, error)
	// ReadAnswer reads a one-off line that stays out of history, ignoring
	// anything typed before the prompt appeared.
	ReadAnswer(ctx context.Context, prompt string) (string, error)
	// ReadKey shows prompt and waits for one of the keys in valid. Other
	// keys are ignored. Ctrl-C returns errPromptInterrupt.
	ReadKey(ctx context.Context, prompt string, valid string) (rune, error)
}

// errPromptInterrupt is Ctrl-C pressed while a prompt is open.
var errPromptInterrupt = errors.New("interrupted")

// errLineCleared is Ctrl-C pressed on a line that had input: the line is
// dropped and the prompt is shown again.
var errLineCleared = errors.New("line cleared")

// pasteNewline stands in for a line break inside pasted text while the line
// editor holds it. The editor ends a line at the first newline, so a pasted
// block would otherwise be sent as several separate messages.
const pasteNewline = '⏎'

const (
	bracketedPasteOn  = "\x1b[?2004h"
	bracketedPasteOff = "\x1b[?2004l"
	pasteStart        = "\x1b[200~"
	pasteEnd          = "\x1b[201~"
	keyCtrlC          = 0x03
	keyCtrlD          = 0x04
)

// stdinPump owns stdin. One goroutine reads it for the life of the process
// and hands chunks to whoever is prompting, which makes every prompt
// cancellable: a blocked read on a terminal cannot be interrupted, a receive
// on a channel can.
type stdinPump struct {
	chunks chan []byte
	once   sync.Once
	src    io.Reader
	// tty means src is a terminal, where end-of-file is a keypress
	// (Ctrl-D in line mode) and not the end of the input.
	tty bool
}

func newStdinPump(src io.Reader, tty bool) *stdinPump {
	return &stdinPump{chunks: make(chan []byte, 16), src: src, tty: tty}
}

// maxTerminalEOFs is how many end-of-file reads in a row a terminal may
// return before it is treated as gone (a closed window, a dead pty).
const maxTerminalEOFs = 64

func (p *stdinPump) start() {
	p.once.Do(func() {
		go func() {
			defer close(p.chunks)
			buf := make([]byte, 4096)
			eofs := 0
			for {
				n, err := p.src.Read(buf)
				if n > 0 {
					eofs = 0
					chunk := make([]byte, n)
					copy(chunk, buf[:n])
					p.chunks <- chunk
				}
				if err == nil {
					continue
				}
				// Ctrl-D typed while the terminal is in line mode shows up
				// as end-of-file. Pass it on as the key it was and keep
				// reading.
				if p.tty && errors.Is(err, io.EOF) && eofs < maxTerminalEOFs {
					eofs++
					p.chunks <- []byte{keyCtrlD}
					continue
				}
				return
			}
		}()
	})
}

// read returns the next chunk of input, io.EOF when stdin is closed, or the
// context error.
func (p *stdinPump) read(ctx context.Context) ([]byte, error) {
	p.start()
	select {
	case chunk, ok := <-p.chunks:
		if !ok {
			return nil, io.EOF
		}
		return chunk, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// drain throws away input typed before a prompt was shown, so a stray
// keypress cannot answer a question the person has not seen yet.
func (p *stdinPump) drain(settle time.Duration) {
	p.start()
	deadline := time.After(settle)
	for {
		select {
		case _, ok := <-p.chunks:
			if !ok {
				return
			}
		case <-deadline:
			return
		}
	}
}

// editorIO adapts the pump to the io.ReadWriter the line editor wants. On the
// way in it joins pasted lines and watches for Ctrl-C.
type editorIO struct {
	ctx  context.Context
	pump *stdinPump
	out  io.Writer

	pending     []byte
	paste       pasteFilter
	interrupted bool
	touched     bool // a key other than Ctrl-C or Ctrl-D arrived
}

func (e *editorIO) Write(p []byte) (int, error) {
	return e.out.Write(p)
}

func (e *editorIO) Read(p []byte) (int, error) {
	for len(e.pending) == 0 {
		chunk, err := e.pump.read(e.ctx)
		if err != nil {
			return 0, err
		}
		chunk = e.paste.filter(chunk)
		if i := bytes.IndexByte(chunk, keyCtrlC); i >= 0 && !e.paste.active {
			// Keep what was typed before Ctrl-C, drop what follows: the
			// editor ends the read at Ctrl-C.
			if i > 0 {
				e.touched = true
			}
			e.interrupted = true
			chunk = chunk[:i+1]
		} else if len(chunk) > 0 && !(len(chunk) == 1 && chunk[0] == keyCtrlD) {
			e.touched = true
		}
		e.pending = chunk
	}
	n := copy(p, e.pending)
	e.pending = e.pending[n:]
	return n, nil
}

// pasteFilter strips bracketed-paste markers from terminal input and turns
// line breaks inside a paste into pasteNewline. It carries partial markers
// across reads.
type pasteFilter struct {
	active bool
	carry  []byte
	lastCR bool
}

func (f *pasteFilter) filter(chunk []byte) []byte {
	data := append(f.carry, chunk...)
	f.carry = nil
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		b := data[i]
		if b == 0x1b {
			rest := data[i:]
			marker := pasteStart
			if f.active {
				marker = pasteEnd
			}
			if bytes.HasPrefix(rest, []byte(marker)) {
				f.active = !f.active
				f.lastCR = false
				i += len(marker)
				continue
			}
			if len(rest) < len(marker) && bytes.HasPrefix([]byte(marker), rest) {
				// Possibly the first bytes of a marker: wait for the rest.
				f.carry = append(f.carry, rest...)
				break
			}
		}
		if f.active && (b == '\r' || b == '\n') {
			// CRLF counts as one line break.
			if !(b == '\n' && f.lastCR) {
				out = append(out, string(pasteNewline)...)
			}
			f.lastCR = b == '\r'
			i++
			continue
		}
		f.lastCR = false
		out = append(out, b)
		i++
	}
	return out
}

// lineHistory keeps submitted lines for recall with the arrow keys. It is
// shared by every prompt of a session.
type lineHistory struct {
	lines []string // most recent last
}

const maxHistory = 200

func (h *lineHistory) Add(entry string) {
	entry = strings.TrimSpace(entry)
	if entry == "" || strings.HasPrefix(entry, "/") {
		return
	}
	if n := len(h.lines); n > 0 && h.lines[n-1] == entry {
		return
	}
	h.lines = append(h.lines, entry)
	if len(h.lines) > maxHistory {
		h.lines = h.lines[len(h.lines)-maxHistory:]
	}
}

func (h *lineHistory) Len() int { return len(h.lines) }

func (h *lineHistory) At(idx int) string {
	return h.lines[len(h.lines)-1-idx]
}

// noHistory is used for one-off answers that should not be recalled later.
type noHistory struct{}

func (noHistory) Add(string)    {}
func (noHistory) Len() int      { return 0 }
func (noHistory) At(int) string { panic("empty history") }

// termPrompter prompts on a real terminal. It switches the terminal to raw
// mode only while a prompt is open; between prompts the terminal is in its
// normal mode so streamed output and Ctrl-C behave as usual.
type termPrompter struct {
	in      *os.File
	out     io.Writer
	pump    *stdinPump
	history *lineHistory
	width   func() int
}

func newTermPrompter(in *os.File, out io.Writer, width func() int) *termPrompter {
	return &termPrompter{
		in:      in,
		out:     out,
		pump:    newStdinPump(in, true),
		history: &lineHistory{},
		width:   width,
	}
}

func (p *termPrompter) ReadLine(ctx context.Context, prompt string) (string, error) {
	for {
		line, err := p.readLine(ctx, prompt, p.history)
		if errors.Is(err, errLineCleared) {
			continue
		}
		return line, err
	}
}

// ReadAnswer reads a one-off answer (for example to an agent's question). It
// ignores input typed before the prompt appeared and stays out of history.
func (p *termPrompter) ReadAnswer(ctx context.Context, prompt string) (string, error) {
	for {
		p.pump.drain(30 * time.Millisecond)
		line, err := p.readLine(ctx, prompt, noHistory{})
		if errors.Is(err, errLineCleared) {
			continue
		}
		return line, err
	}
}

func (p *termPrompter) readLine(ctx context.Context, prompt string, history term.History) (string, error) {
	fd := int(p.in.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(fd, state)

	io.WriteString(p.out, bracketedPasteOn)
	defer io.WriteString(p.out, bracketedPasteOff)

	rw := &editorIO{ctx: ctx, pump: p.pump, out: p.out}
	editor := term.NewTerminal(rw, prompt)
	editor.History = history
	if w := p.width(); w > 0 {
		_ = editor.SetSize(w, 24)
	}

	line, err := editor.ReadLine()
	switch {
	case rw.interrupted:
		io.WriteString(p.out, "^C\r\n")
		if rw.touched {
			return "", errLineCleared
		}
		return "", errPromptInterrupt
	case err == nil:
		return strings.ReplaceAll(line, string(pasteNewline), "\n"), nil
	case errors.Is(err, io.EOF):
		io.WriteString(p.out, "\r\n")
		return "", io.EOF
	default:
		if ctx.Err() != nil {
			// The prompt was withdrawn: erase it so later output starts clean.
			io.WriteString(p.out, "\r\x1b[2K")
			return "", ctx.Err()
		}
		io.WriteString(p.out, "\r\n")
		return "", err
	}
}

func (p *termPrompter) ReadKey(ctx context.Context, prompt string, valid string) (rune, error) {
	fd := int(p.in.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return 0, err
	}
	defer term.Restore(fd, state)

	// A key pressed before the prompt was visible must not answer it.
	p.pump.drain(30 * time.Millisecond)
	io.WriteString(p.out, prompt)
	for {
		chunk, err := p.pump.read(ctx)
		if err != nil {
			// Erase the unanswered prompt so later output starts clean.
			io.WriteString(p.out, "\r\x1b[2K")
			if errors.Is(err, io.EOF) {
				return 0, errPromptInterrupt
			}
			return 0, err
		}
		for _, b := range chunk {
			if b == keyCtrlC {
				io.WriteString(p.out, "^C\r\n")
				return 0, errPromptInterrupt
			}
			key := rune(b)
			if key >= 'A' && key <= 'Z' {
				key += 'a' - 'A'
			}
			if strings.ContainsRune(valid, key) {
				io.WriteString(p.out, string(key)+"\r\n")
				return key, nil
			}
		}
	}
}
