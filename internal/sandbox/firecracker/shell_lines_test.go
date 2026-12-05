package firecracker

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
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
	f.Fuzz(func(t *testing.T, b []byte) {
		s := newShellLines()
		s.Write(b)
		s.Write(b)
		s.Flush()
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
