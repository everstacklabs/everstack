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
// starting from cursor home or an erase-display. Repainted text that matches
// the grid never marks a row dirty, even when a repaint spans frames. In a
// frame that started a repaint, a dirty row is logged only if it is not one
// of the lines logged recently, so a reattach does not relog the screen but
// `clear; echo hi` still logs "hi". A fresh session's first repaint (nothing
// logged yet) is the screen it attached to, and is not logged at all.
//
// Full-screen programs (codex, vim, less, htop) draw on the alternate screen
// and redraw it in place; logging their rows flooded the Logs tab with
// animation frames. Their CSI ?1049h never reaches us: tmux consumes it and
// instead redraws the whole pane, which is what we see (captured from tmux
// 3.2a with the rootfs config, 3.3a and 3.8, see testdata/shell_tui). A pane redraw starts at cursor home
// and visits every row in order, each ending with an erase-in-line; normal
// output never does that, and `clear` arrives as an erase-display instead.
// We follow such a sweep and hold its rows back until it resolves. If it
// replaced a non-blank screen right after a line ended (cursor at the start
// of a blank row) with a blank one, or one mostly of lines never logged,
// a program took the screen: app mode, nothing is logged, and the shell
// screen is kept. A later sweep back to that screen, or to one mostly of
// lines already logged, is the program exiting: the restored screen counts
// as history and logging resumes. A sweep right after an erase-display or a
// scroll of the whole region (tmux catching up with fast output) never
// enters app mode, and a few line feeds in a row that scroll the whole
// screen leave it, so a missed exit cannot keep suppressing real output
// for long (less and vim scrolling by a line move the cursor up between
// line feeds, so they stay in app mode). The screen a sweep replaced counts
// as known when deciding, also as substrings, so a resize redrawing the
// same lines moved or re-wrapped does not look like a program starting.
// Telling the gateway about the alternate screen from the guest (tmux's
// alternate_on) would be exact, but needs a protocol change, and guests
// already deployed (self-hosted ones don't auto-upgrade) would not send it.
//
// Programs that redraw lines in place without a screen switch (spinners,
// multi-line progress, an inline UI like Claude Code's) are handled per row:
// a change to a row whose text was already logged makes it live. A live row
// is not logged at frame end; it is logged, if it ended up different, once
// output moves on below it, scrolls it off, erases it, or the session ends.
// So such a block logs as first drawn and as left, not every state between.
// A carriage-return rewrite of the line still being written was already one
// line, its final state.
//
// The guest is untrusted: it can send any bytes. Every numeric parameter is
// clamped, rows are capped at maxShellLineRunes, the grid at maxShellRows,
// and an escape sequence still unterminated after maxShellPending bytes is
// dropped, so no input can panic, grow memory without bound, or spin. A
// sweep saves a row only when it first changes it, so a cursor-home costs
// nothing, and the rewrap search in knownRows is capped (maxWrapSearch).
//
// Not modelled: wide (CJK) cells, origin mode, tab stops other than every 8
// columns, and the screen width (a line tmux wraps is one row here). Known
// gaps of the full-screen rules: a program that clears the screen itself
// before tmux redraws (top) is logged once as drawn and then per row as it
// changes. A connection that attaches while a program owns the screen (a
// reopened tab, a reconnect after a restart) never sees it start; the
// guest's tmux is asked instead (StartInApp). A program killed without
// restoring the screen keeps app mode on
// until line output scrolls the screen (appExitScrolls), and the lines
// before that are lost.
type shellLines struct {
	rows    [][]rune
	dirty   []bool
	row     int
	col     int
	top     int // scroll region, 0-based inclusive
	bottom  int
	repaint bool
	// attaching holds the repaint rule across frames while a new connection
	// receives tmux's redraw of the screen it attached to, which can span
	// several PTY reads. The connection ends it (EndAttach).
	attaching bool
	pending   []byte // incomplete escape sequence or UTF-8 rune from the last frame
	out       []string

	// recent holds the last maxShellRecent logged lines (with counts in
	// recentN) for the repaint rule above.
	recent  []string
	recentN map[string]int

	// logged is, per row, the text the log already holds for it (or that
	// was on screen at attach); live marks rows rewritten in place since.
	// Both move with the rows when they scroll.
	logged []string
	live   []bool

	// elSinceText is set by an erase-in-line and cleared by text: tmux
	// ends every row of a pane redraw with one.
	elSinceText bool
	// clearing is set by an erase-display and cleared by text, so the
	// cursor-home of a `clear` does not start a sweep.
	clearing bool
	// sweep tracks a possible full-pane redraw: cursor home, then each
	// row in order down to the last. sweepFrom is where the cursor was
	// before it. sweepPre holds what the rows the sweep changed held
	// before, trimmed, saved as each is first changed (outside app mode),
	// so a cursor-home costs nothing.
	sweep        bool
	sweepChanged bool
	sweepAt      int
	sweepFromRow int
	sweepFromCol int
	sweepPre     map[int]string

	// app is set while a full-screen program owns the screen (see the
	// type comment); main is the shell screen it replaced, trimmed rows.
	app  bool
	main []string
	// appScrolls counts line feeds in a row that scrolled the whole screen
	// in app mode, with no cursor movement between (see lineFeed).
	appScrolls int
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
	// maxShellPending bounds an escape sequence carried across frames.
	maxShellPending = 4096
	maxShellRecent  = 512
	// sweepSlack is how many rows short of the bottom a pane redraw may
	// end and still count as one (see sweepStep).
	sweepSlack = 3
	// minWrapMatch and maxWrapSearch bound the re-wrapped line match in
	// knownRows: short rows ("~", "1") match only whole, and the search
	// stays cheap whatever the guest sends.
	minWrapMatch  = 8
	maxWrapSearch = 4 << 20
	// appExitScrolls is how many whole-screen line-feed scrolls in a row
	// end app mode (see lineFeed).
	appExitScrolls = 3
)

func newShellLines() *shellLines {
	s := &shellLines{recentN: make(map[string]int)}
	s.resize(defaultShellRows)
	return s
}

// newAttachingShellLines is newShellLines for a connection that attaches to
// an existing tmux session: nothing is logged until EndAttach.
func newAttachingShellLines() *shellLines {
	s := newShellLines()
	s.attaching = true
	return s
}

// EndAttach ends the attach redraw: what is on screen now is history, and
// only changes from here on are logged.
func (s *shellLines) EndAttach() {
	if !s.attaching {
		return
	}
	s.attaching = false
	s.markHistory()
}

// markHistory treats every row on screen as already logged: changes to them
// from here on are rewrites in place, not new lines.
//
// The cursor's row is the exception: it is the prompt being typed on, and
// is logged as usual once the cursor leaves it.
func (s *shellLines) markHistory() {
	for r := range s.rows {
		s.dirty[r] = false
		s.live[r] = false
		s.logged[r] = trimRow(s.rows[r])
	}
	s.logged[s.row] = ""
}

func trimRow(row []rune) string {
	return strings.TrimRight(string(row), " ")
}

// StartInApp tells a model that is still attaching that a full-screen
// program already owns the screen: the guest's tmux reports the pane on the
// alternate screen (see probeAltScreen). This connection never saw the
// program start, so without it every frame the program draws would log as
// new rows. main is the shell screen behind the program, top row first.
//
// main is guest output: it is cut to maxShellRows rows of at most
// maxShellLineRunes. It keeps its own height (the pane's), which the grid
// takes on from tmux's scroll region when the answer comes before the
// redraw. Its lines also count as recently logged (the connection before
// this one logged them), so the redraw back to the shell screen when the
// program exits ends app mode even after a resize has dropped main.
func (s *shellLines) StartInApp(main []string) {
	if !s.attaching {
		return
	}
	rows := make([]string, min(len(main), maxShellRows))
	for r := range rows {
		l := main[r]
		if utf8.RuneCountInString(l) > maxShellLineRunes {
			l = string([]rune(l)[:maxShellLineRunes])
		}
		rows[r] = strings.TrimRight(l, " ")
		if rows[r] != "" {
			s.remember(rows[r])
		}
	}
	s.app = true
	s.main = rows
	s.appScrolls = 0
	for r := range s.rows {
		s.dirty[r] = false
		s.live[r] = false
	}
}

// Attaching reports whether EndAttach is still pending.
func (s *shellLines) Attaching() bool { return s.attaching }

func (s *shellLines) resize(h int) {
	if h < 1 {
		h = 1
	}
	if h > maxShellRows {
		h = maxShellRows
	}
	s.endSweep()
	for len(s.rows) < h {
		s.rows = append(s.rows, nil)
		s.dirty = append(s.dirty, false)
		s.logged = append(s.logged, "")
		s.live = append(s.live, false)
	}
	if len(s.rows) > h {
		// Rows cut off the bottom are gone from the screen; keep whatever
		// was still unlogged.
		for r := h; r < len(s.rows); r++ {
			s.emitRow(r)
		}
		s.rows = s.rows[:h]
		s.dirty = s.dirty[:h]
		s.logged = s.logged[:h]
		s.live = s.live[:h]
	}
	if s.main != nil && len(s.main) != h {
		s.main = nil // a resized screen can't be compared row for row
	}
	s.top, s.bottom = 0, h-1
	if s.row >= h {
		s.row = h - 1
	}
}

// Write feeds PTY output and returns the lines it completed.
func (s *shellLines) Write(p []byte) []string {
	s.out = nil
	s.repaint = s.attaching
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
				if len(b)-i > maxShellPending {
					// Unterminated for too long: drop the ESC and read on.
					i++
					continue
				}
				s.pending = append(s.pending, b[i:]...)
				s.settle()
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
				s.settle()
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
	s.endSweep()
	for r := range s.rows {
		s.emitRow(r)
	}
	return s.out
}

// emitRow logs row r if it holds unlogged text. In app mode nothing is
// logged. A live row is logged only if it ended up different from what was
// logged for it.
func (s *shellLines) emitRow(r int) {
	if r < 0 || r >= len(s.rows) || !s.dirty[r] || s.app {
		return
	}
	s.dirty[r] = false
	wasLive := s.live[r]
	s.live[r] = false
	l := trimRow(s.rows[r])
	if l == "" {
		s.logged[r] = ""
		return
	}
	if wasLive && l == s.logged[r] {
		return
	}
	s.logged[r] = l
	if s.repaint && (len(s.recent) == 0 || s.recentN[l] > 0) {
		return // redrawn, not new
	}
	s.out = append(s.out, l)
	s.remember(l)
}

// remember adds l to the recently logged lines.
func (s *shellLines) remember(l string) {
	s.recent = append(s.recent, l)
	s.recentN[l]++
	if len(s.recent) > maxShellRecent {
		old := s.recent[0]
		s.recent = s.recent[1:]
		if s.recentN[old]--; s.recentN[old] <= 0 {
			delete(s.recentN, old)
		}
	}
}

func (s *shellLines) put(r rune) {
	if s.col >= maxShellLineRunes {
		return
	}
	row := s.rows[s.row]
	if s.col < len(row) && row[s.col] == r {
		s.col++
		s.elSinceText = false
		s.clearing = false
		return
	}
	s.saveRow()
	row = s.rows[s.row]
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
	s.elSinceText = false
	s.clearing = false
}

// startRepaint marks the rest of this frame as a possible repaint. Rows
// finished before it (output above the cursor) are logged first, under the
// normal rule: they are new, whatever follows.
func (s *shellLines) startRepaint() {
	if !s.repaint {
		s.settle()
		s.repaint = true
	}
}

// startSweep runs at cursor home: what follows may be tmux redrawing the
// whole pane. Outside app mode, not right after an erase-display (`clear`)
// or a scroll of the whole region (tmux catching up with fast output): what
// follows those is new output. In app mode always, since some tmux versions
// erase before redrawing the restored shell screen.
func (s *shellLines) startSweep() {
	s.endSweep()
	if s.clearing && !s.app {
		return
	}
	s.sweep = true
	s.sweepChanged = false
	s.sweepAt = 0
	s.sweepFromRow, s.sweepFromCol = s.row, s.col
}

// saveRow records the cursor row's text before a sweep first changes it.
// Every write that changes a row calls it first.
func (s *shellLines) saveRow() {
	if !s.sweep || s.app {
		return
	}
	if s.sweepPre == nil {
		s.sweepPre = make(map[int]string)
	}
	if _, ok := s.sweepPre[s.row]; !ok {
		s.sweepPre[s.row] = trimRow(s.rows[s.row])
	}
}

// preRow is row r's text from before the current sweep.
func (s *shellLines) preRow(r int) string {
	if l, ok := s.sweepPre[r]; ok {
		return l
	}
	return trimRow(s.rows[r])
}

// sweepStep follows the cursor from row s.row to r during a sweep. A pane
// redraw visits every row in order and ends each with an erase-in-line.
// Reaching the last row completes it. Any other move ends it, and completes
// it if it got within sweepSlack rows of the bottom: the model has no
// width, so a line tmux wraps across two rows takes one here.
func (s *shellLines) sweepStep(r int) {
	switch {
	case s.row == s.sweepAt && r == s.sweepAt+1 && s.elSinceText:
		s.sweepAt = r
		if r == len(s.rows)-1 {
			s.completeSweep()
		}
	case r == s.sweepAt && s.row != r:
		// the jump home that started it
	case s.sweepAt > 0 && s.sweepAt >= len(s.rows)-1-sweepSlack:
		s.completeSweep()
	default:
		s.endSweep()
	}
}

func (s *shellLines) endSweep() {
	s.sweep = false
	s.sweepPre = nil
}

// completeSweep classifies a finished full-pane redraw that changed the
// screen (the last row is still to be drawn and is not compared).
//
// Outside app mode, right after a program started (sweepFresh), a redraw to
// a blank screen or one mostly of lines never logged is tmux switching to
// that program's alternate screen: enter app mode and keep the shell screen
// as main. In app mode, a redraw back to main, or to a screen mostly of
// lines main or the log already hold, is the program exiting.
func (s *shellLines) completeSweep() {
	if !s.sweepChanged {
		s.endSweep()
		return
	}
	n := min(s.sweepAt, len(s.rows)-1)
	if !s.app {
		fresh := s.sweepFromCol == 0 && s.preRow(s.sweepFromRow) == ""
		var pre []string
		if fresh {
			pre = make([]string, len(s.rows))
			for r := range s.rows {
				pre[r] = s.preRow(r)
			}
		}
		s.endSweep()
		if !fresh || !hasText(pre) {
			return // not after a line ended, or nothing replaced (attach, clear)
		}
		// The screen it replaced counts as known, also re-wrapped: a resize
		// redraws the same lines, moved or split differently.
		if known, total := s.knownRows(n, pre); total == 0 || 2*known < total {
			s.app = true
			s.main = pre
			for r := range s.rows {
				s.dirty[r] = false
				s.live[r] = false
			}
		}
		return
	}
	s.endSweep()
	if s.main != nil && sameRows(s.main, s.rows, n) {
		s.leaveApp()
		return
	}
	if known, total := s.knownRows(n, s.main); total > 0 && 2*known >= total {
		s.leaveApp()
	}
}

// knownRows counts the non-blank rows above row n, and how many of them are
// a recently logged line or one of rows, or (if at least minWrapMatch long)
// part of rows' text, as when a resize wraps a line differently. The
// substring search is skipped when it would cost more than maxWrapSearch.
func (s *shellLines) knownRows(n int, rows []string) (known, total int) {
	set := make(map[string]bool, len(rows))
	for _, l := range rows {
		if l != "" {
			set[l] = true
		}
	}
	joined := strings.Join(rows, "")
	search := len(joined)*n <= maxWrapSearch
	for r := 0; r < n && r < len(s.rows); r++ {
		l := trimRow(s.rows[r])
		if l == "" {
			continue
		}
		total++
		if s.recentN[l] > 0 || set[l] ||
			(search && utf8.RuneCountInString(l) >= minWrapMatch && strings.Contains(joined, l)) {
			known++
		}
	}
	return known, total
}

func hasText(rows []string) bool {
	for _, l := range rows {
		if l != "" {
			return true
		}
	}
	return false
}

func sameRows(a []string, b [][]rune, n int) bool {
	if len(a) < n || len(b) < n {
		return false
	}
	for r := 0; r < n; r++ {
		if a[r] != trimRow(b[r]) {
			return false
		}
	}
	return true
}

// leaveApp ends app mode. The screen now showing is history, not new
// output: a restored shell screen is not logged again.
func (s *shellLines) leaveApp() {
	if !s.app {
		return
	}
	s.app = false
	s.main = nil
	s.appScrolls = 0
	s.markHistory()
}

// touch marks the cursor row changed.
//
// Outside a repaint, a change to a row whose text was already logged is a
// rewrite in place (a spinner, a progress bar, an inline UI redrawing
// itself): the row turns live and is held back until output moves on below
// it. A change to a fresh row is that move: live rows above it are logged
// now, in their final state.
func (s *shellLines) touch() {
	r := s.row
	s.dirty[r] = true
	if s.sweep {
		s.sweepChanged = true
	}
	if s.app || s.live[r] {
		return
	}
	if s.logged[r] != "" {
		s.live[r] = true
		return
	}
	if s.sweep {
		// Logged once the sweep resolves: it may be a program taking
		// over the screen, and none of this is logged then.
		return
	}
	for i := 0; i < r; i++ {
		if s.live[i] {
			s.emitRow(i)
		}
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
	if r != s.row {
		if s.sweep {
			s.sweepStep(r)
		}
		s.elSinceText = false
	}
	s.row = r
}

// settle logs the unlogged rows other than the cursor's, top to bottom. It
// runs at the end of every frame.
func (s *shellLines) settle() {
	if s.sweep {
		return // held until the sweep completes or breaks
	}
	for r := range s.rows {
		if r != s.row && !s.live[r] {
			s.emitRow(r)
		}
	}
}

// lineFeed moves the cursor down a row, scrolling at the bottom of the
// region.
func (s *shellLines) lineFeed() {
	if s.row == s.bottom {
		if s.app && s.top == 0 && s.bottom == len(s.rows)-1 {
			// Line output scrolls the whole screen line after line; a
			// full-screen program (less scrolling by a line) moves the
			// cursor back up to draw. After a few such line feeds in a
			// row, leave app mode so a missed exit cannot keep
			// suppressing output: the screen is history, the lines
			// ending now are new.
			if s.appScrolls++; s.appScrolls >= appExitScrolls {
				// The rows those line feeds ended sit just above the
				// cursor, about to scroll; they stay unlogged.
				lo := max(s.top, s.row-appExitScrolls+1)
				ended := append([]bool(nil), s.dirty[lo:s.row+1]...)
				s.leaveApp()
				copy(s.dirty[lo:s.row+1], ended)
			}
		}
		s.scrollUp(1)
		return
	}
	s.moveTo(s.row + 1)
}

// scrollUp moves the scroll region's rows up by n; rows leaving the top are
// emitted first. Other rows keep their unlogged state as they move.
func (s *shellLines) scrollUp(n int) {
	s.endSweep()
	n = min(n, s.bottom-s.top+1)
	for ; n > 0; n-- {
		s.emitRow(s.top)
		copy(s.rows[s.top:s.bottom], s.rows[s.top+1:s.bottom+1])
		copy(s.dirty[s.top:s.bottom], s.dirty[s.top+1:s.bottom+1])
		copy(s.logged[s.top:s.bottom], s.logged[s.top+1:s.bottom+1])
		copy(s.live[s.top:s.bottom], s.live[s.top+1:s.bottom+1])
		s.rows[s.bottom], s.dirty[s.bottom] = nil, false
		s.logged[s.bottom], s.live[s.bottom] = "", false
	}
}

func (s *shellLines) scrollDown(n int) {
	s.endSweep()
	n = min(n, s.bottom-s.top+1)
	for ; n > 0; n-- {
		s.emitRow(s.bottom)
		copy(s.rows[s.top+1:s.bottom+1], s.rows[s.top:s.bottom])
		copy(s.dirty[s.top+1:s.bottom+1], s.dirty[s.top:s.bottom])
		copy(s.logged[s.top+1:s.bottom+1], s.logged[s.top:s.bottom])
		copy(s.live[s.top+1:s.bottom+1], s.live[s.top:s.bottom])
		s.rows[s.top], s.dirty[s.top] = nil, false
		s.logged[s.top], s.live[s.top] = "", false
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
		for j < len(b) && b[j] >= 0x20 && b[j] <= 0x3f {
			j++
		}
		if j >= len(b) {
			return 0, false
		}
		if b[j] < 0x40 || b[j] > 0x7e {
			// Malformed (a control byte, ESC or non-ASCII before the final
			// byte): drop what was read and let the caller handle b[j].
			return j, true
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
		s.appScrolls = 0
		if s.row == s.top {
			s.scrollDown(1)
		} else {
			s.moveTo(s.row - 1)
		}
	case 'c': // full reset
		s.endSweep()
		s.leaveApp()
		s.startRepaint()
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
	case 'A', 'B', 'e', 'E', 'F', 'd', 'H', 'f':
		s.appScrolls = 0
	}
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
			s.startRepaint()
			s.startSweep()
		}
		s.moveTo(r - 1)
		s.col = c - 1
	case 'J': // erase in display
		s.endSweep()
		s.clearing = true
		switch csiArg(params, 0, 0) {
		case 0:
			if s.col == 0 {
				s.eraseRows(s.row, len(s.rows)-1) // the whole row goes
			} else {
				s.eraseLine(0)
				s.eraseRows(s.row+1, len(s.rows)-1)
			}
		case 1:
			s.eraseLine(1)
			s.eraseRows(0, s.row-1)
		default:
			s.startRepaint()
			s.eraseRows(0, len(s.rows)-1)
		}
	case 'K': // erase in line
		mode := csiArg(params, 0, 0)
		s.eraseLine(mode)
		if mode != 1 {
			s.elSinceText = true
		}
	case 'P': // delete characters
		row := s.rows[s.row]
		if s.col < len(row) {
			s.saveRow()
			end := min(s.col+n, len(row))
			s.rows[s.row] = append(row[:s.col], row[end:]...)
			s.touch()
		}
	case '@': // insert blanks
		row := s.rows[s.row]
		if s.col < len(row) {
			s.saveRow()
			blanks := []rune(strings.Repeat(" ", min(n, maxShellLineRunes-s.col)))
			row = append(row[:s.col], append(blanks, row[s.col:]...)...)
			s.rows[s.row] = row[:min(len(row), maxShellLineRunes)]
			s.touch()
		}
	case 'X': // erase characters
		row := s.rows[s.row]
		for k := s.col; k < s.col+n && k < len(row); k++ {
			if row[k] != ' ' {
				s.saveRow()
				row[k] = ' '
				s.touch()
			}
		}
	case 'S': // scroll up
		if n > 1 && n >= s.bottom-s.top+1 {
			s.clearing = true
		}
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
		s.endSweep()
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
			s.saveRow()
			s.rows[s.row] = row[:s.col]
			s.touch()
		}
	case 1:
		s.saveRow()
		for k := 0; k <= s.col && k < len(row); k++ {
			row[k] = ' '
		}
		s.touch()
	default:
		if len(row) > 0 {
			s.saveRow()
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
		s.logged[r] = ""
	}
}

// csiArg returns the idx-th numeric CSI parameter, or def when it is missing,
// empty, malformed, negative or (for parameters whose default is non-zero)
// zero. Values are capped at maxShellLineRunes; callers that use one as a row
// count clamp further to the grid.
func csiArg(params string, idx, def int) int {
	parts := strings.Split(params, ";")
	if idx >= len(parts) || parts[idx] == "" {
		return def
	}
	v, err := strconv.Atoi(parts[idx])
	if err != nil || v < 0 || (v == 0 && def > 0) {
		return def
	}
	return min(v, maxShellLineRunes)
}
