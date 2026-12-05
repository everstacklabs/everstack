package firecracker

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// shellLines turns the raw PTY byte stream of an interactive shell into the
// finished lines a person would read on screen, for the Logs tab.
//
// Teeing each PTY frame straight into the log buffer (what this replaced)
// logged every echoed keystroke, prompt redraw and tmux repaint as its own
// entry: "sandbox:/wo", "rkspace$", a bare prompt per Enter. A shell's
// output is not a byte log, it is edits to a screen, and the guest shell runs
// inside tmux, which positions the cursor absolutely and scrolls with CSI S.
//
// So this keeps a small screen model: a grid of rows, the cursor, and the
// scroll region tmux announces. Writes mark a row dirty only when they change
// it. At the end of each frame every dirty row except the cursor's is logged,
// top to bottom; rows scrolled off the top or erased are logged as they go.
// That yields "sandbox:/workspace$ ls" as one line, then the output lines, in
// order, and keeps the line being typed open until Enter.
//
// Repaints: tmux redraws the whole screen after attach, resize or clear,
// starting from cursor home or an erase-display. From that point to the end
// of the frame, writes land on the grid without marking rows dirty, so text
// already on screen is not logged twice. Repainted text that matches the grid
// is never dirty even when a repaint spans frames.
//
// Not modelled: wide (CJK) cells, origin mode, tab stops other than every 8
// columns, and full-screen apps' cell-level redraws beyond what the rules
// above suppress.
type shellLines struct {
	rows    [][]rune
	dirty   []bool
	row     int
	col     int
	top     int // scroll region, 0-based inclusive
	bottom  int
	repaint bool
	pending []byte // incomplete escape sequence or UTF-8 rune from the last frame
	out     []string
}

const (
	// maxShellLineRunes bounds one row; a program writing megabytes
	// without a newline should not grow memory without limit.
	maxShellLineRunes = 4096
	// defaultShellRows is the grid height until the guest announces a
	// scroll region. Plain shells (no tmux) never do; they only need
	// line feeds to scroll.
	defaultShellRows = 200
	maxShellRows     = 500
)

func newShellLines() *shellLines {
	s := &shellLines{}
	s.resize(defaultShellRows)
	return s
}

func (s *shellLines) resize(h int) {
	if h < 1 {
		h = 1
	}
	if h > maxShellRows {
		h = maxShellRows
	}
	for len(s.rows) < h {
		s.rows = append(s.rows, nil)
		s.dirty = append(s.dirty, false)
	}
	if len(s.rows) > h {
		// Rows cut off the bottom are gone from the screen; keep whatever
		// was still unlogged.
		for r := h; r < len(s.rows); r++ {
			s.emitRow(r)
		}
		s.rows = s.rows[:h]
		s.dirty = s.dirty[:h]
	}
	s.top, s.bottom = 0, h-1
	if s.row >= h {
		s.row = h - 1
	}
}

// Write feeds PTY output and returns the lines it completed.
func (s *shellLines) Write(p []byte) []string {
	s.out = nil
	s.repaint = false
	b := p
	if len(s.pending) > 0 {
		b = append(append([]byte(nil), s.pending...), p...)
		s.pending = nil
	}
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c == 0x1b:
			used, ok := s.escape(b[i:])
			if !ok {
				s.pending = append(s.pending, b[i:]...)
				return s.out
			}
			i += used
		case c == '\n', c == 0x0b, c == 0x0c:
			s.lineFeed()
			i++
		case c == '\r':
			s.col = 0
			i++
		case c == '\b':
			if s.col > 0 {
				s.col--
			}
			i++
		case c == '\t':
			s.col = (s.col/8 + 1) * 8
			i++
		case c < 0x20 || c == 0x7f:
			i++
		default:
			r, size := utf8.DecodeRune(b[i:])
			if r == utf8.RuneError && size <= 1 && !utf8.FullRune(b[i:]) {
				s.pending = append(s.pending, b[i:]...)
				return s.out
			}
			s.put(r)
			i += size
		}
	}
	s.settle()
	return s.out
}

// Flush returns every row still unlogged, top to bottom. Called when the
// session ends so a last command typed without Enter, or output with no
// trailing newline, is not lost.
func (s *shellLines) Flush() []string {
	s.out = nil
	for r := range s.rows {
		s.emitRow(r)
	}
	return s.out
}

func (s *shellLines) emitRow(r int) {
	if r < 0 || r >= len(s.rows) || !s.dirty[r] {
		return
	}
	s.dirty[r] = false
	if l := strings.TrimRight(string(s.rows[r]), " "); l != "" {
		s.out = append(s.out, l)
	}
}

func (s *shellLines) put(r rune) {
	if s.col >= maxShellLineRunes {
		return
	}
	row := s.rows[s.row]
	if s.col < len(row) && row[s.col] == r {
		s.col++
		return
	}
	for len(row) < s.col {
		row = append(row, ' ')
	}
	if s.col < len(row) {
		row[s.col] = r
	} else {
		row = append(row, r)
	}
	s.rows[s.row] = row
	s.touch()
	s.col++
}

// touch marks the cursor row changed, unless the change is a repaint.
func (s *shellLines) touch() {
	if !s.repaint {
		s.dirty[s.row] = true
	}
}

// moveTo puts the cursor on row r. It logs nothing: rows are settled at the
// end of each frame (see settle), because tmux routinely moves the cursor off
// the row being typed on (a line feed or CSI S scroll at the bottom) and back
// onto it within one frame to keep echoing.
func (s *shellLines) moveTo(r int) {
	if r < 0 {
		r = 0
	}
	if r >= len(s.rows) {
		r = len(s.rows) - 1
	}
	s.row = r
}

// settle logs the unlogged rows other than the cursor's, top to bottom. It
// runs at the end of every frame. After a repaint it does nothing: the
// repaint frame rewrote what was already on screen.
func (s *shellLines) settle() {
	if s.repaint {
		return
	}
	for r := range s.rows {
		if r != s.row {
			s.emitRow(r)
		}
	}
}

// lineFeed moves the cursor down a row, scrolling at the bottom of the
// region.
func (s *shellLines) lineFeed() {
	if s.row == s.bottom {
		s.scrollUp(1)
		return
	}
	s.moveTo(s.row + 1)
}

// scrollUp moves the scroll region's rows up by n; rows leaving the top are
// emitted first. Other rows keep their unlogged state as they move.
func (s *shellLines) scrollUp(n int) {
	for ; n > 0; n-- {
		s.emitRow(s.top)
		copy(s.rows[s.top:s.bottom], s.rows[s.top+1:s.bottom+1])
		copy(s.dirty[s.top:s.bottom], s.dirty[s.top+1:s.bottom+1])
		s.rows[s.bottom], s.dirty[s.bottom] = nil, false
	}
}

func (s *shellLines) scrollDown(n int) {
	for ; n > 0; n-- {
		s.emitRow(s.bottom)
		copy(s.rows[s.top+1:s.bottom+1], s.rows[s.top:s.bottom])
		copy(s.dirty[s.top+1:s.bottom+1], s.dirty[s.top:s.bottom])
		s.rows[s.top], s.dirty[s.top] = nil, false
	}
}

// escape consumes one escape sequence at the start of b. It reports how many
// bytes it used, or ok=false when b ends before the sequence does.
func (s *shellLines) escape(b []byte) (used int, ok bool) {
	if len(b) < 2 {
		return 0, false
	}
	switch b[1] {
	case '[':
		j := 2
		for j < len(b) && (b[j] < 0x40 || b[j] > 0x7e) {
			j++
		}
		if j >= len(b) {
			return 0, false
		}
		s.csi(string(b[2:j]), b[j])
		return j + 1, true
	case ']', 'P', 'X', '^', '_': // string sequences end at BEL or ST
		for j := 2; j < len(b); j++ {
			if b[j] == 0x07 {
				return j + 1, true
			}
			if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
				return j + 2, true
			}
		}
		return 0, false
	case '(', ')', '*', '+', '#', '%':
		if len(b) < 3 {
			return 0, false
		}
		return 3, true
	case 'D': // index
		s.lineFeed()
	case 'E': // next line
		s.col = 0
		s.lineFeed()
	case 'M': // reverse index
		if s.row == s.top {
			s.scrollDown(1)
		} else {
			s.moveTo(s.row - 1)
		}
	case 'c': // full reset
		s.repaint = true
		s.eraseRows(0, len(s.rows)-1)
		s.resize(len(s.rows))
		s.moveTo(0)
		s.col = 0
	}
	return 2, true
}

func (s *shellLines) csi(params string, final byte) {
	if params != "" && (params[0] == '?' || params[0] == '>' || params[0] == '=' || params[0] == '<') {
		return // private modes: cursor visibility, mouse, bracketed paste, ...
	}
	n := csiArg(params, 0, 1)
	switch final {
	case 'A': // cursor up
		s.moveTo(s.row - n)
	case 'B', 'e': // cursor down
		s.moveTo(s.row + n)
	case 'C', 'a': // cursor forward
		s.col += n
	case 'D': // cursor back
		s.col -= n
	case 'E': // cursor next line
		s.moveTo(s.row + n)
		s.col = 0
	case 'F': // cursor previous line
		s.moveTo(s.row - n)
		s.col = 0
	case 'G', '`': // cursor horizontal absolute
		s.col = n - 1
	case 'd': // line position absolute
		s.moveTo(n - 1)
	case 'H', 'f': // cursor position
		r, c := n, csiArg(params, 1, 1)
		if r == 1 && c == 1 {
			// Home is where tmux starts every full repaint.
			s.repaint = true
		}
		s.moveTo(r - 1)
		s.col = c - 1
	case 'J': // erase in display
		switch csiArg(params, 0, 0) {
		case 0:
			s.eraseLine(0)
			s.eraseRows(s.row+1, len(s.rows)-1)
		case 1:
			s.eraseLine(1)
			s.eraseRows(0, s.row-1)
		default:
			s.repaint = true
			s.eraseRows(0, len(s.rows)-1)
		}
	case 'K': // erase in line
		s.eraseLine(csiArg(params, 0, 0))
	case 'P': // delete characters
		row := s.rows[s.row]
		if s.col < len(row) {
			end := min(s.col+n, len(row))
			s.rows[s.row] = append(row[:s.col], row[end:]...)
			s.touch()
		}
	case '@': // insert blanks
		row := s.rows[s.row]
		if s.col < len(row) {
			blanks := []rune(strings.Repeat(" ", n))
			s.rows[s.row] = append(row[:s.col], append(blanks, row[s.col:]...)...)
			s.touch()
		}
	case 'X': // erase characters
		row := s.rows[s.row]
		for k := s.col; k < s.col+n && k < len(row); k++ {
			if row[k] != ' ' {
				row[k] = ' '
				s.touch()
			}
		}
	case 'S': // scroll up
		s.scrollUp(n)
	case 'T': // scroll down
		s.scrollDown(n)
	case 'L': // insert lines: scroll the part of the region below the cursor down
		if s.row >= s.top && s.row <= s.bottom {
			top := s.top
			s.top = s.row
			s.scrollDown(n)
			s.top = top
		}
	case 'M': // delete lines: scroll the part of the region below the cursor up
		if s.row >= s.top && s.row <= s.bottom {
			top := s.top
			s.top = s.row
			s.scrollUp(n)
			s.top = top
		}
	case 'r': // set scroll region; tmux sends the full screen height here
		t, bt := csiArg(params, 0, 1), csiArg(params, 1, 0)
		if t == 1 && bt > 0 && bt != len(s.rows) {
			s.resize(bt)
		}
		if bt <= 0 || bt > len(s.rows) {
			bt = len(s.rows)
		}
		if t-1 < bt-1 {
			s.top, s.bottom = t-1, bt-1
		}
		s.moveTo(0)
		s.col = 0
	}
	if s.col < 0 {
		s.col = 0
	}
	if s.col > maxShellLineRunes {
		s.col = maxShellLineRunes
	}
}

func (s *shellLines) eraseLine(mode int) {
	row := s.rows[s.row]
	switch mode {
	case 0:
		if s.col < len(row) {
			s.rows[s.row] = row[:s.col]
			s.touch()
		}
	case 1:
		for k := 0; k <= s.col && k < len(row); k++ {
			row[k] = ' '
		}
		s.touch()
	default:
		if len(row) > 0 {
			s.rows[s.row] = row[:0]
			s.touch()
		}
	}
}

// eraseRows blanks rows lo..hi. Anything unlogged on them is emitted first:
// `clear` should not swallow the output it clears.
func (s *shellLines) eraseRows(lo, hi int) {
	for r := max(lo, 0); r <= hi && r < len(s.rows); r++ {
		s.emitRow(r)
		s.rows[r] = nil
	}
}

// csiArg returns the idx-th numeric CSI parameter, or def when it is missing,
// empty or (for parameters whose default is non-zero) zero.
func csiArg(params string, idx, def int) int {
	parts := strings.Split(params, ";")
	if idx >= len(parts) || parts[idx] == "" {
		return def
	}
	v, err := strconv.Atoi(parts[idx])
	if err != nil {
		return def
	}
	if v == 0 && def > 0 {
		return def
	}
	return v
}
