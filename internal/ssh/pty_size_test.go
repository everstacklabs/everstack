package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// captureSessionRequests runs a real SSH handshake over an in-memory pipe,
// lets drive issue requests on a session, and returns each request's type
// and raw payload as the server received them.
func captureSessionRequests(t *testing.T, drive func(*ssh.Session) error) map[string][]byte {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	srvCfg.AddHostKey(signer)

	// Loopback TCP, not net.Pipe: both ends write their version string
	// first, which deadlocks on an unbuffered pipe.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan map[string][]byte, 1)
	go func() {
		sConn, err := ln.Accept()
		if err != nil {
			got <- nil
			return
		}
		defer sConn.Close()
		_, chans, reqs, err := ssh.NewServerConn(sConn, srvCfg)
		if err != nil {
			got <- nil
			return
		}
		go ssh.DiscardRequests(reqs)
		out := map[string][]byte{}
		for nc := range chans {
			ch, in, err := nc.Accept()
			if err != nil {
				break
			}
			for req := range in {
				out[req.Type] = req.Payload
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				if req.Type == "window-change" {
					break
				}
			}
			ch.Close()
			break
		}
		got <- out
	}()

	cConn, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn, chans, reqs, err := ssh.NewClientConn(cConn, ln.Addr().String(), &ssh.ClientConfig{
		User:            "u",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(conn, chans, reqs)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := drive(sess); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-got:
		if out == nil {
			t.Fatal("server handshake failed")
		}
		return out
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the server to see the requests")
	}
	return nil
}

func TestTerminalSizeFromRealClientRequests(t *testing.T) {
	reqs := captureSessionRequests(t, func(s *ssh.Session) error {
		if err := s.RequestPty("xterm-256color", 52, 211, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
			return err
		}
		return s.WindowChange(61, 238)
	})

	got, ok := parsePtyReqSize(reqs["pty-req"])
	if !ok || got != (ptySize{rows: 52, cols: 211}) {
		t.Fatalf("pty-req size = %+v ok=%v, want 52 rows x 211 cols", got, ok)
	}
	got, ok = parseWindowChangeSize(reqs["window-change"])
	if !ok || got != (ptySize{rows: 61, cols: 238}) {
		t.Fatalf("window-change size = %+v ok=%v, want 61 rows x 238 cols", got, ok)
	}
}

func TestTerminalSizeRejectsUnusablePayloads(t *testing.T) {
	if _, ok := parseWindowChangeSize([]byte{0, 0, 0, 80}); ok {
		t.Error("short window-change payload parsed")
	}
	if _, ok := parsePtyReqSize(nil); ok {
		t.Error("empty pty-req payload parsed")
	}
	zero := ssh.Marshal(struct{ Cols, Rows, W, H uint32 }{0, 0, 0, 0})
	if _, ok := parseWindowChangeSize(zero); ok {
		t.Error("0x0 window-change accepted")
	}
	huge := ssh.Marshal(struct{ Cols, Rows, W, H uint32 }{1 << 20, 40, 0, 0})
	if got, ok := parseWindowChangeSize(huge); !ok || got.cols != 0xffff || got.rows != 40 {
		t.Errorf("oversized window-change = %+v ok=%v, want cols clamped to 65535", got, ok)
	}
}

func TestResizeShellSendsKnownSizeOnly(t *testing.T) {
	var calls []ptySize
	sess := &sandbox.ShellSession{Resize: func(rows, cols uint16) error {
		calls = append(calls, ptySize{rows: rows, cols: cols})
		return nil
	}}
	resizeShell(sess, ptySize{})
	resizeShell(sess, ptySize{rows: 52, cols: 211})
	resizeShell(nil, ptySize{rows: 52, cols: 211})
	if len(calls) != 1 || calls[0] != (ptySize{rows: 52, cols: 211}) {
		t.Fatalf("resize calls = %+v, want exactly one 52x211", calls)
	}
}
