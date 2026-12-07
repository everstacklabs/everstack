package firecracker

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func feed(s *shellLines, chunks ...string) []string {
	var out []string
	for _, c := range chunks {
		out = append(out, s.Write([]byte(c))...)
	}
	return out
}

func TestShellLines(t *testing.T) {
	esc := "\x1b"
	cases := []struct {
		name   string
		chunks []string
		want   []string
		flush  []string
	}{
		{
			name:   "echoed keystrokes become one command line",
			chunks: []string{"sandbox:/workspace$ ", "l", "s", "\r\n", "a.txt  b.txt\r\n", "sandbox:/workspace$ "},
			want:   []string{"sandbox:/workspace$ ls", "a.txt  b.txt"},
			flush:  []string{"sandbox:/workspace$"},
		},
		{
			name:   "backspace and erase-in-line edit the line",
			chunks: []string{"$ ecoh", "\b", esc + "[K", "\b" + esc + "[K", "ho hi\r\n"},
			want:   []string{"$ echo hi"},
		},
		{
			name:   "carriage return overwrites",
			chunks: []string{"50%\r100%\r\n"},
			want:   []string{"100%"},
		},
		{
			name:   "escape sequence split across frames leaves no residue",
			chunks: []string{"ok" + esc + "[3", "1mred" + esc + "[0m\r\n"},
			want:   []string{"okred"},
		},
		{
			name:   "osc title and private modes are dropped",
			chunks: []string{esc + "]0;title\x07" + esc + "[?2004h" + "text\r\n"},
			want:   []string{"text"},
		},
		{
			name:   "utf-8 rune split across frames",
			chunks: []string{"caf\xc3", "\xa9\r\n"},
			want:   []string{"café"},
		},
		{
			name: "repaint from home does not relog the screen",
			chunks: []string{
				"$ ls\r\na.txt\r\n$ ",
				esc + "[H$ ls" + esc + "[K\r\na.txt" + esc + "[K\r\n$ " + esc + "[K",
				"pwd\r\n/workspace\r\n",
			},
			want: []string{"$ ls", "a.txt", "$ pwd", "/workspace"},
		},
		{
			name:   "clear logs what it wipes; the fresh prompt stays open",
			chunks: []string{"$ echo hi\r\nhi\r\n$ clear", "\r\n" + esc + "[H" + esc + "[2J$ "},
			want:   []string{"$ echo hi", "hi", "$ clear"},
			flush:  []string{"$"},
		},
		{
			// tmux at the bottom of the screen: scroll up, then move the
			// cursor back onto the row being typed. The half-typed row must
			// not be logged on its own.
			name: "tmux scroll keeps the typed row together",
			chunks: []string{
				esc + "[1;3r" + esc + "[3;1H$ ",
				"\r" + esc + "[2S" + esc + "[1;3Hecho x\r\nx" + esc + "[K\r\n" + esc + "[K$ ",
			},
			want:  []string{"$ echo x", "x"},
			flush: []string{"$"},
		},
		{
			name:   "long line without newline is bounded",
			chunks: []string{strings.Repeat("a", maxShellLineRunes+100)},
			flush:  []string{strings.Repeat("a", maxShellLineRunes)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newShellLines()
			got := feed(s, c.chunks...)
			if !reflect.DeepEqual(got, c.want) && !(len(got) == 0 && len(c.want) == 0) {
				t.Errorf("lines = %q, want %q", got, c.want)
			}
			if f := s.Flush(); !reflect.DeepEqual(f, c.flush) && !(len(f) == 0 && len(c.flush) == 0) {
				t.Errorf("flush = %q, want %q", f, c.flush)
			}
		})
	}
}

// TestShellLinesTmuxCapture replays PTY output recorded from a real tmux
// session (tmux 3.4, status off, bash with PS1='sandbox:\w$ ', as the guest
// agent runs it): typing with echo, a typo fixed with backspace, a window
// resize, clear, a carriage-return overwrite, 35 commands fast enough to make
// tmux scroll with CSI S, history recall and exit.
func TestShellLinesTmuxCapture(t *testing.T) {
	raw, err := os.ReadFile("testdata/tmux_session_frames.json")
	if err != nil {
		t.Fatal(err)
	}
	var frames []string
	if err := json.Unmarshal(raw, &frames); err != nil {
		t.Fatal(err)
	}
	s := newAttachingShellLines()
	var got []string
	for i, f := range frames {
		b, err := base64.StdEncoding.DecodeString(f)
		if err != nil {
			t.Fatal(err)
		}
		if i == 4 { // the first frame after the first keystroke
			s.EndAttach()
		}
		got = append(got, s.Write(b)...)
	}
	got = append(got, s.Flush()...)

	const p = "sandbox:/workspace$"
	want := []string{
		p + " ls", "a.txt  b.txt",
		p + " echo hello world", "hello world",
		p + " eho fixed typo", "bash: eho: command not found",
		p + " mkdir -p /workspace/preview-qa",
		p + " for i in 1 2 3; do echo line $i; done", "line 1", "line 2", "line 3",
		p + " clear",
		p + ` printf "a\rb\n"`, "b",
	}
	for i := 0; i <= 24; i++ {
		want = append(want, fmt.Sprintf("%s echo scroll%d", p, i), fmt.Sprintf("scroll%d", i))
	}
	for i := 25; i <= 34; i++ {
		want = append(want, fmt.Sprintf("%s echo scroll%d", p, i), fmt.Sprintf("scroll%d", i))
	}
	want = append(want,
		p+" echo scroll34", "scroll34", // recalled with the up arrow
		p+" exit", "exit", "[exited]",
	)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %d lines, want %d", len(got), len(want))
		for i := 0; i < max(len(got), len(want)); i++ {
			var g, w string
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if g != w {
				t.Errorf("line %d: got %q want %q", i, g, w)
			}
		}
	}
}

// The guest controls every byte; none of these may panic, grow memory
// without bound, or spin.
func TestShellLinesHostileInput(t *testing.T) {
	esc := "\x1b"
	inputs := []string{
		esc + "[-5;10r\r\n\r\n\r\n",
		"hello\r" + esc + "[-1P",
		"hello\r" + esc + "[-1@",
		"hello\r" + esc + "[50000000@",
		"hello\r" + strings.Repeat(esc+"[4000@", 1000),
		esc + "[9223372036854775807S" + esc + "[9223372036854775807T",
		esc + "[200000000L" + esc + "[200000000M",
		esc + "[99999;99999H" + "x" + esc + "[99999G" + "y",
		esc + "[99999r" + esc + "[0;0r" + esc + "[5;3r",
		esc + "c" + esc + "[2J" + esc + "M" + esc + "M",
	}
	for _, in := range inputs {
		s := newShellLines()
		s.Write([]byte(in))
		s.Write([]byte("after\r\n"))
		s.Flush()
		for r, row := range s.rows {
			if len(row) > maxShellLineRunes {
				t.Fatalf("%q: row %d grew to %d runes", in, r, len(row))
			}
		}
	}
}

func TestShellLinesUnterminatedSequenceIsBounded(t *testing.T) {
	s := newShellLines()
	s.Write([]byte("\x1b]0;never ends"))
	var got []string
	for i := 0; i < 2000; i++ {
		got = append(got, s.Write([]byte(fmt.Sprintf("line %d\r\n", i)))...)
	}
	if len(s.pending) > maxShellPending {
		t.Fatalf("pending grew to %d bytes", len(s.pending))
	}
	if len(got) == 0 || got[len(got)-1] != "line 1999" {
		t.Fatalf("logging never resumed after an unterminated OSC; last lines %q", got[max(0, len(got)-3):])
	}
}

// `clear; echo hi` arrives as one frame: the clear (cursor home + erase)
// and then new output. The output is new and must be logged.
func TestShellLinesOutputAfterClearInSameFrame(t *testing.T) {
	esc := "\x1b"
	s := newShellLines()
	got := feed(s,
		"$ clear; echo hi; echo there",
		"\r\n"+esc+"[H"+esc+"[2Jhi\r\nthere\r\n$ ",
	)
	want := []string{"$ clear; echo hi; echo there", "hi", "there"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func FuzzShellLines(f *testing.F) {
	f.Add([]byte("\x1b[1;3r\x1b[3;1H$ ls\r\n"))
	f.Add([]byte("\x1b[-5;10r\n\n\n"))
	f.Add([]byte("hello\r\x1b[-1P\x1b[9@\x1b]0;t\x07"))
	// a screen switch in, an app redraw, and back
	f.Add([]byte("\x1b[1;3r$ x\r\n\x1b[H\x1b[K\r\n\x1b[K\r\n\x1b[K\x1b[Ha\x1b[K\x1b[H$ x\x1b[K\r\n\x1b[K\r\n\x1b[K"))
	f.Add([]byte("a 1\r\nb 1\r\n\x1b[2Aa 2\x1b[K\r\n\x1b[5S\x1b[2J\x1bc"))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := newShellLines()
		s.Write(b)
		s.Write(b)
		s.Flush()
		n := len(s.rows)
		if n > maxShellRows || len(s.dirty) != n || len(s.logged) != n || len(s.live) != n {
			t.Fatalf("grid out of shape: %d rows, %d dirty, %d logged, %d live", n, len(s.dirty), len(s.logged), len(s.live))
		}
		if len(s.main) > maxShellRows || len(s.sweepPre) > maxShellRows {
			t.Fatalf("snapshots grew: main %d, sweepPre %d", len(s.main), len(s.sweepPre))
		}
	})
}

// tmux's redraw on attach can be larger than one PTY read, so it arrives
// split across frames. None of it is new output.
func TestShellLinesAttachRepaintSplitAcrossFrames(t *testing.T) {
	esc := "\x1b"
	var b strings.Builder
	b.WriteString(esc + "[?1049h" + esc + "[H" + esc + "[2J" + esc + "[1;40r" + esc + "[H")
	for i := 0; i < 39; i++ {
		fmt.Fprintf(&b, "old output line %d%s[K\r\n", i, esc)
	}
	b.WriteString("sandbox:/workspace$ " + esc + "[K")
	repaint := b.String()
	for _, cut := range []int{10, 40, len(repaint) / 3, len(repaint) / 2, len(repaint) - 30} {
		s := newAttachingShellLines()
		got := feed(s, repaint[:cut], repaint[cut:])
		if len(got) != 0 {
			t.Fatalf("cut at %d: attach repaint logged %d lines, first %q", cut, len(got), got[0])
		}
		s.EndAttach() // the user typed
		if got := feed(s, "ls\r\na.txt\r\nsandbox:/workspace$ "); !reflect.DeepEqual(got, []string{"sandbox:/workspace$ ls", "a.txt"}) {
			t.Fatalf("cut at %d: after attach got %q", cut, got)
		}
	}
}

type shellCapture struct {
	Note        string   `json:"note"`
	EndAttachAt int      `json:"endAttachAt"`
	Frames      []string `json:"frames"`
	Want        []string `json:"want"`
	// AltMain is `tmux capture-pane -a -p` before attaching: what
	// probeAltScreen hands StartInApp on a reattach.
	AltMain []string `json:"altMain"`
}

func loadShellCapture(t *testing.T, name string) (shellCapture, [][]byte) {
	t.Helper()
	raw, err := os.ReadFile("testdata/shell_tui/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var c shellCapture
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	frames := make([][]byte, len(c.Frames))
	for i, f := range c.Frames {
		if frames[i], err = base64.StdEncoding.DecodeString(f); err != nil {
			t.Fatal(err)
		}
	}
	return c, frames
}

// replayShellCapture feeds frames as the connection would: attaching, with
// the attach ended at the first keystroke.
func replayShellCapture(frames [][]byte, endAttachAt int) []string {
	s := newAttachingShellLines()
	var got []string
	for i, f := range frames {
		if i == endAttachAt {
			s.EndAttach()
		}
		got = append(got, s.Write(f)...)
	}
	return append(got, s.Flush()...)
}

func diffLines(t *testing.T, got, want []string) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	t.Errorf("got %d lines, want %d", len(got), len(want))
	for i := 0; i < max(len(got), len(want)); i++ {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d: got %q want %q", i, g, w)
		}
	}
}

// TestShellLinesFullScreenCaptures replays real tmux output (see each
// fixture's note) of full-screen and self-redrawing programs. Their screens
// are not logged; the command that started them, and everything after they
// exit, is. Plain shell use logs exactly what it did before.
func TestShellLinesFullScreenCaptures(t *testing.T) {
	const p = "/workspace ❯"
	cases := map[string][]string{
		// The bug report: codex's animated logo flooded the Logs tab.
		"codex_logo": {
			"sandbox:/tmp/ws$ codex",
			"sandbox:/tmp/ws$ ^C",
			"sandbox:/tmp/ws$ clear",
			"sandbox:/tmp/ws$ echo after", "after",
			"sandbox:/tmp/ws$",
			"[server exited]",
		},
		"codex": {
			p + " codex",
			// printed on the shell screen before codex switches screens
			`WARNING: proceeding, even though we could not create PATH aliases: Refusing to create helper binaries under temporary dir "/tmp" (codex_home: AbsolutePathBuf("/tmp/codexhome"))`,
			p, p, // Ctrl-C at the prompt
			p + " clear",
			p + " echo after", "after",
			p,
			"[detached (from session s)]",
		},
		"vim":  {p + " seq 1 5 > f.txt; vim f.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		"htop": {p + " htop", p + " echo after", "after", p, "[detached (from session s)]"},
		"less": {p + " seq 1 200 > g.txt; less g.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		// top clears the screen itself, so tmux shows no screen switch: its
		// first screen is logged like command output, then each row's final
		// state once, as it leaves, instead of every refresh.
		"top": {
			p + " top -d 0.5",
			"top - 22:14:16 up 1 day,  2:31,  0 user,  load average: 1.94, 2.08, 4.02",
			"Tasks:   6 total,   1 running,   5 sleeping,   0 stopped,   0 zombie",
			"%Cpu(s):  0.0 us,  0.0 sy,  0.0 ni,100.0 id,  0.0 wa,  0.0 hi,  0.0 si,  0.0 st",
			"MiB Mem :  11317.2 total,   5638.1 free,   3807.1 used,   2203.8 buff/cache",
			"MiB Swap:  12341.2 total,  11504.5 free,    836.8 used.   7510.1 avail Mem",
			"    PID USER      PR  NI    VIRT    RES    SHR S  %CPU  %MEM     TIME+ COMMAND",
			"      1 sandbox   20   0    2340   1400   1292 S   0.0   0.0   0:00.00 sh",
			"      7 sandbox   20   0   15404  10628   5344 S   0.0   0.1   0:00.01 python3",
			"     10 sandbox   20   0    5672   3756   2852 S   0.0   0.0   0:00.00 tmux: server",
			"     11 sandbox   20   0    7908   5396   3428 S   0.0   0.0   0:00.33 zsh",
			"     39 sandbox   20   0    5224   3208   2676 S   0.0   0.0   0:00.00 tmux: client",
			"     52 sandbox   20   0    8928   4856   2656 R   0.0   0.0   0:00.01 top",
			"top - 22:14:18 up 1 day,  2:31,  0 user,  load average: 1.94, 2.08, 4.02",
			"%Cpu(s):  0.8 us,  0.0 sy,  0.0 ni, 98.2 id,  0.3 wa,  0.0 hi,  0.8 si,  0.0 st",
			"     10 sandbox   20   0    5672   3772   2852 S   0.0   0.0   0:00.00 tmux: server",
			p + " echo after", "after", p, "[detached (from session s)]",
		},
		"progress": {
			p + ` for i in $(seq 1 50); do printf "\rprogress %d%%" $((i*2)); sleep 0.02; done; echo`,
			"progress 100%",
			p + " echo after", "after", p, "[detached (from session s)]",
		},
		// Two lines rewritten in place: logged as first drawn and as left.
		"multibar": {
			p + ` for i in 1 2 3 4 5; do printf 'a %d\nb %d\n' $i $i; sleep 0.1; printf '\033[2A'; done; printf '\n\n'; echo`,
			"end", // the command wrapped
			"a 1", "b 1",
			"a 5", "b 5",
			"end",
			p + " echo after", "after", p, "[detached (from session s)]",
		},
		// As before this change, except the search line's later states,
		// which are rewrites in place. The completion list logging ahead of
		// its command line, and the over-long line logged in pieces (the
		// model has no width), are as before.
		"zshedit": {
			"apt.conf.d/      auth.conf.d/     keyrings/        preferences.d/   sources.list.d/  trusted.gpg.d/",
			p + " ls /etc/apt/",
			p + " echo one", "one",
			"bck-i-search: _",
			p + " echo one", "one",
			p + " echo " + strings.Repeat("x", 102),
			strings.Repeat("x", 48),
			strings.Repeat("x", 150),
			p,
			p + " echo afterctrl-l", "afterctrl-l",
			p, "[detached (from session s)]",
		},
		// A reopened tab attaching while vim runs: vim's screen is
		// history. The command line on the shell screen tmux restores when
		// vim exits was never logged by this connection, so it is, once.
		"reattach_vim": {p + " seq 1 5 > f.txt; vim f.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		// less and vim scrolling by a line line-feed at the bottom of the
		// screen, as a shell does; they must not end app mode.
		"less_lines": {p + " seq 1 200 > g.txt; less g.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		"vim_scroll": {p + " seq 1 300 > h.txt; vim h.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		"plain":      nil, // want is in the fixture

		// The same on the Firecracker rootfs's tmux and config.
		"rootfs_codex":        {p + " codex", `WARNING: proceeding, even though we could not create PATH aliases: Refusing to create helper binaries under temporary dir "/tmp" (codex_home: AbsolutePathBuf("/tmp/codexhome"))`, p, p, p + " clear", p + " echo after", "after", p, "[detached (from session s)]"},
		"rootfs_vim":          {p + " seq 1 5 > f.txt; vim f.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		"rootfs_htop":         {p + " htop", p + " echo after", "after", p, "[detached (from session s)]"},
		"rootfs_less_lines":   {p + " seq 1 200 > g.txt; less g.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		"rootfs_reattach_vim": {p + " seq 1 5 > f.txt; vim f.txt", p + " echo after", "after", p, "[detached (from session s)]"},
		"rootfs_plain":        nil,
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			c, frames := loadShellCapture(t, name)
			if want == nil {
				want = c.Want
			}
			diffLines(t, replayShellCapture(frames, c.EndAttachAt), want)
		})
	}
}

// Byte shapes tmux sends to its client, on a 4-row screen.
func TestShellLinesFullScreenRules(t *testing.T) {
	const esc = "\x1b"
	el := esc + "[K"
	// tmux redrawing the whole pane from home, one row per entry, each row
	// ending with an erase-in-line.
	paneRedraw := func(rows ...string) string {
		var b strings.Builder
		b.WriteString(esc + "[H")
		for i, r := range rows {
			if i > 0 {
				b.WriteString("\r\n")
			}
			b.WriteString(r + el)
		}
		return b.String()
	}
	start := esc + "[1;4r" + "$ vim\r\n"
	enter := paneRedraw("", "", "", "") // tmux 3.3a: blank alternate screen
	app := esc + "[H1" + el + "\r\n~" + el + esc + "[4;1H\"f\" 1L" +
		esc + "[2;1Hframe one" + el + esc + "[2;1Hframe two" + el + esc + "[4;1H"
	restore := paneRedraw("$ vim", "", "", "") + esc + "[2;1H"
	after := "$ echo hi\r\nhi\r\n$ "
	cases := []struct {
		name   string
		stream string
		want   []string
	}{
		{
			name:   "alternate screen app is not logged",
			stream: start + enter + app + restore + after,
			want:   []string{"$ vim", "$ echo hi", "hi", "$"},
		},
		{
			// tmux 3.8 erases below the cursor before the restore redraw.
			name:   "restore after an erase-display",
			stream: start + enter + app + esc + "[2;1H" + esc + "[J" + restore + after,
			want:   []string{"$ vim", "$ echo hi", "hi", "$"},
		},
		{
			// The app draws its first screen in the same redraw (less).
			name:   "app painted in the switching redraw",
			stream: start + paneRedraw("10", "11", "12", ":") + esc + "[39S" + paneRedraw("13", "14", "15", ":") + restore + after,
			want:   []string{"$ vim", "$ echo hi", "hi", "$"},
		},
		{
			// Fast output: tmux drops what it can't keep up with, scrolls
			// the whole screen off and redraws from home. It is all output.
			name:   "tmux catching up with fast output",
			stream: start + "1\r\n2\r\n" + esc + "[4S" + paneRedraw("7", "8", "9", "10") + "\r\n$ ",
			want:   []string{"$ vim", "1", "2", "7", "8", "9", "10", "$"},
		},
		{
			name:   "clear then output, as tmux sends it",
			stream: esc + "[1;4r" + "$ clear; echo hi\r\n" + esc + "[2d" + esc + "[J" + esc + "[H" + el + "hi\r\n$ ",
			want:   []string{"$ clear; echo hi", "hi", "$"},
		},
		{
			// A resize or refresh repaints the same screen: nothing changes.
			name:   "unchanged redraw",
			stream: start + "out\r\n" + paneRedraw("$ vim", "out", "", "") + esc + "[3;1H" + after,
			want:   []string{"$ vim", "out", "$ echo hi", "hi", "$"},
		},
		{
			// A resize redraws the same lines, moved or wrapped differently,
			// often while the cursor waits at the start of a blank row. That
			// is not a program starting: output after it is logged. (The
			// re-wrapped pieces are logged too, as before; the model has no
			// width to know them.)
			name:   "resize redraw of the same lines",
			stream: start + "a fairly long output line\r\nnext\r\n" + paneRedraw("a fairly long", " output line", "next", "") + esc + "[4;1H" + "more\r\n$ ",
			want:   []string{"$ vim", "a fairly long output line", "next", "a fairly long", " output line", "more", "$"},
		},
		{
			// A shell scrolls the whole screen with line feeds; an app that
			// does is treated as gone, so app mode can't stay stuck.
			name:   "line feed at the bottom leaves app mode",
			stream: start + enter + app + esc + "[4;1H" + el + "$ ls\r\na.txt\r\nb.txt\r\n$ ",
			want:   []string{"$ vim", "$ ls", "a.txt", "b.txt", "$"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run := func(chunks ...string) []string {
				s := newShellLines()
				got := feed(s, chunks...)
				return append(got, s.Flush()...)
			}
			diffLines(t, run(c.stream), c.want)
			// Where frames split the stream must not matter.
			for cut := 1; cut < len(c.stream); cut++ {
				if got := run(c.stream[:cut], c.stream[cut:]); !reflect.DeepEqual(got, c.want) {
					t.Fatalf("split at %d (%q | %q): got %q", cut, c.stream[max(0, cut-12):cut], c.stream[cut:min(len(c.stream), cut+12)], got)
				}
			}
		})
	}
}

// Lines rewritten in place (multi-line progress, an inline UI redrawing
// itself) are logged as they were first finished and in their final state,
// not every state between.
func TestShellLinesRewriteInPlace(t *testing.T) {
	const esc = "\x1b"
	s := newShellLines()
	got := feed(s,
		esc+"[1;4r$ run\r\n",
		"a 1\r\nb 1\r\n",
		esc+"[2Aa 2"+esc+"[K\r\nb 2"+esc+"[K\r\n",
		esc+"[2Aa 3"+esc+"[K\r\nb 3"+esc+"[K\r\n",
		esc+"[2Aa 3"+esc+"[K\r\nb 3"+esc+"[K\r\n", // redrawn unchanged
		"done\r\n$ ",
	)
	diffLines(t, got, []string{"$ run", "a 1", "b 1", "a 3", "b 3", "done"})
}

// The coding agent can start in a new shell before the attach redraw is
// over: its screen switch must still be seen.
func TestShellLinesAppStartsWhileAttaching(t *testing.T) {
	const esc = "\x1b"
	el := esc + "[K"
	s := newAttachingShellLines()
	got := feed(s,
		esc+"[1;4r"+esc+"[H$ "+el+"\r\n"+el+"\r\n"+el+"\r\n"+el+esc+"[1;3H", // attach redraw
		"\r\nStarting codex.\r\n",
		esc+"[H"+el+"\r\n"+el+"\r\n"+el+"\r\n"+el, // codex switches screens
		esc+"[Hlogo frame 1"+el+esc+"[Hlogo frame 2"+el,
	)
	s.EndAttach() // the user types into codex
	got = append(got, feed(s, esc+"[2;1Hhello"+el, esc+"[3;1Hthinking"+el+"\r\n")...)
	got = append(got, s.Flush()...)
	if len(got) != 0 {
		t.Fatalf("logged %q, want nothing from the app", got)
	}
}

// A cursor-home costs nothing however big the screen: the guest can send
// one every three bytes.
func TestShellLinesCursorHomeIsCheap(t *testing.T) {
	s := newShellLines()
	var b strings.Builder
	b.WriteString("\x1b[1;500r")
	for r := 0; r < 500; r++ {
		b.WriteString("x\r\x1b[4000@\x1b[4095Gy\r\n")
	}
	s.Write([]byte(b.String()))
	homes := []byte(strings.Repeat("\x1b[H", 100_000))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	s.Write(homes)
	runtime.ReadMemStats(&after)
	// Parsing allocates a little per sequence; copying the grid would be
	// megabytes per home.
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
		t.Fatalf("100k cursor-homes on a full grid allocated %d bytes", alloc)
	}
}

// A tab reopened (or reconnected after a restart) on a session where codex
// already owns the screen never sees codex start. Without the guest's answer
// every codex frame logs as new rows; with it (StartInApp, whether it lands
// before tmux's redraw or at the end of the attach) nothing codex drew is
// logged, and logging resumes once codex exits and tmux restores the shell.
func TestShellLinesReattachIntoApp(t *testing.T) {
	c, frames := loadShellCapture(t, "reattach_codex")
	if c.AltMain == nil {
		t.Fatal("fixture has no altMain")
	}
	p := "sandbox:/tmp/ws$"
	want := []string{
		// what codex prints on the shell screen as it quits
		"Disconnected from this task. Any running work continues.",
		"To reconnect, run:",
		"  codex resume 00000000-0000-0000-0000-000000000000",
		"Stop the current turn: run codex agents, select this task, and press x.",
		p + " ^C", p + " clear", p + " echo after", "after", p, "[detached (from session s)]",
	}
	for _, at := range []int{0, c.EndAttachAt} {
		t.Run(fmt.Sprintf("answer at frame %d", at), func(t *testing.T) {
			s := newAttachingShellLines()
			var got []string
			for i, f := range frames {
				if i == at {
					s.StartInApp(c.AltMain)
				}
				if i == c.EndAttachAt {
					s.EndAttach()
				}
				got = append(got, s.Write(f)...)
			}
			diffLines(t, append(got, s.Flush()...), want)
		})
	}
	// Old guests can't answer: the gap this closes.
	if got := replayShellCapture(frames, c.EndAttachAt); len(got) < 2*len(want) {
		t.Fatalf("without the probe the replay logged %d lines; the fixture no longer shows the bug", len(got))
	}
}

func TestShellLinesStartInAppOnlyWhileAttaching(t *testing.T) {
	s := newAttachingShellLines()
	s.EndAttach()
	s.StartInApp([]string{"sandbox:/workspace$ vim"})
	if s.app {
		t.Fatal("StartInApp after the attach ended must not enter app mode")
	}
	if got := feed(s, "hello\r\n"); !reflect.DeepEqual(got, []string{"hello"}) {
		t.Fatalf("got %q", got)
	}
}

func TestShellLinesStartInAppClampsGuestInput(t *testing.T) {
	s := newAttachingShellLines()
	huge := make([]string, maxShellRows*3)
	for i := range huge {
		huge[i] = strings.Repeat("x", maxShellLineRunes*2)
	}
	s.StartInApp(huge)
	if len(s.main) != maxShellRows {
		t.Fatalf("main has %d rows, want %d", len(s.main), maxShellRows)
	}
	for _, l := range s.main {
		if n := len([]rune(l)); n > maxShellLineRunes {
			t.Fatalf("main row of %d runes", n)
		}
	}
	if len(s.recent) > maxShellRecent {
		t.Fatalf("recent grew to %d", len(s.recent))
	}
}

func TestCaptureRows(t *testing.T) {
	if got := captureRows("a\nb\n\n"); !reflect.DeepEqual(got, []string{"a", "b", ""}) {
		t.Fatalf("got %q", got)
	}
	if got := captureRows(strings.Repeat("x\n", maxShellRows*2)); len(got) != maxShellRows {
		t.Fatalf("got %d rows", len(got))
	}
}
