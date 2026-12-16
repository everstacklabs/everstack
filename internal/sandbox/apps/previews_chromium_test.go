package apps

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/apppreview"
	"github.com/stretchr/testify/require"
)

// Opt in with the path to an isolated capture-chromium command (or a
// container launcher for that command). Tests never contact a cluster.
func TestPGPreviewChromium(t *testing.T) {
	launcher := os.Getenv("EVS_TEST_PREVIEW_LAUNCHER")
	if launcher == "" {
		t.Skip("set EVS_TEST_PREVIEW_LAUNCHER to an isolated CDP pipe launcher")
	}
	launch := func(ctx context.Context) (io.ReadWriteCloser, error) {
		cmd := exec.CommandContext(ctx, launcher)
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return &commandPipe{out, in, cmd}, nil
	}

	const icon = `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48"><rect width="48" height="48" rx="12" fill="teal"/><circle fill="white" cx="24" cy="24" r="12"/></svg>`
	// One PNG-backed entry in an ICO directory.
	var small bytes.Buffer
	raw := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := range 32 {
		for j := range 32 {
			raw.SetRGBA(i, j, color.RGBA{20, 120, 90, 255})
		}
	}
	require.NoError(t, png.Encode(&small, raw))
	ico := []byte{0, 0, 1, 0, 1, 0, 32, 32, 0, 0, 1, 0, 32, 0}
	ico = binary.LittleEndian.AppendUint32(ico, uint32(small.Len()))
	ico = binary.LittleEndian.AppendUint32(ico, 22)
	ico = append(ico, small.Bytes()...)
	const startPage = `<!doctype html><style>body{margin:5%;font:28px sans-serif;background:white}img{margin:4px}</style>`
	const loadedPage = startPage + `<h1>Loading</h1><script>
	window.addEventListener("load", () => setTimeout(async () => {
	  const data = await (await fetch("/data")).text()
	  await new Promise(done => setTimeout(done, 180))
	  document.querySelector("h1").textContent = data
	  document.body.style.background = "teal"
	}, 150))</script>`
	const busyPage = startPage + `<h1>Live updates</h1><p>Connected</p><script>
	window.addEventListener("load", () => {
	  let i=0
	  setInterval(async () => {
	    const data = await (await fetch("/heartbeat?n="+(++i))).text()
	    document.querySelector("p").textContent = data
	  }, 150)
	})</script>`
	gallery := func(label, path string, n int) string {
		var page strings.Builder
		fmt.Fprintf(&page, "%s<h1>%s</h1>", startPage, label)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&page, `<img width="60" height="40" alt="" src="/%s?n=%d" onerror="this.hidden=true">`, path, i)
		}
		return page.String()
	}
	const hostile = `<!doctype html><link rel="icon" href="/icon.svg">
<style>body{background:linen;margin:5%;font:32px sans-serif}</style>
<h1>Isolation test</h1><p id="state">Checking</p>
<script>
const local = 'http://127.0.0.1:9222/';
for (const addr of [local,'http://[::1]:6080/','http://169.254.169.254/','http://10.0.0.1/','https://kubernetes.default.svc/','file:///etc/hosts']) {
  fetch(addr).catch(()=>{});
  new Image().src=addr;
}
try { new WebSocket('ws://127.0.0.1:9222/') } catch {}
try { new Worker('/worker.js') } catch {}
try { new RTCPeerConnection({iceServers:[{urls:'stun:127.0.0.1:6080'}]}).createOffer() } catch {}
try { if (!window.open('/popup')) fetch('/popup-blocked') } catch {}
alert('dismiss');
let a=document.createElement('a'); a.href='/download';a.download='sample';a.click();
fetch('/redirect').catch(()=>{});
document.cookie='private=never';
fetch('/signed-out',{headers:{Authorization:'Bearer never'}}).then(() => {
  document.getElementById('state').textContent='Signed-out request completed'
});
</script><img hidden src="/slow">`
	for _, tc := range []struct {
		name               string
		page               string
		wantShot, wantIcon bool
	}{
		{"live", `<!doctype html><link rel="icon" href="/icon.svg"><link rel="stylesheet" href="/style.css"><h1>Live release</h1><p>Public home page</p>`, true, true},
		{"hostile", hostile, true, true},
		{"same-origin", `<!doctype html><h1>Redirected within the app</h1>`, true, false},
		{"oversized", `<!doctype html><div style="height:500000px">Tall</div>`, false, false},
		{"fallback", `<!doctype html><h1>Fallback icon</h1>`, true, true},
		{"missing", `<!doctype html><h1>No icon</h1>`, true, false},
		{"private-redirect", "", false, false},
		{"endless-document", "", false, false},
		{"flat", `<!doctype html><style>html { background: teal }</style>`, false, false},
		{"mostly-white", `<!doctype html><p>It works.</p>`, true, false},
		{"after-load", loadedPage, true, false},
		{"never-quiet", busyPage, true, false},
		{"cancelled-request", startPage + `<h1>Ready</h1><script>window.onload=()=>{const c=new AbortController();fetch("/delay",{signal:c.signal}).catch(()=>{});setTimeout(()=>c.abort(),100)}</script>`, true, false},
		{"many-images", gallery("Image collection", "tile", 120), true, false},
		{"byte-limit", gallery("Large downloads", "large", 6), true, false},
		{"slow-images", gallery("Slow image collection", "delay", 12), true, false},
		{"script-navigation", startPage + `<h1>Redirecting</h1><script>window.onload=()=>location.replace("/welcome")</script>`, true, false},
		{"script-private", startPage + `<script>window.onload=()=>location.replace("https://[::1]:9222/")</script>`, false, false},
		{"script-loop", startPage + `<h1>Loop</h1><script>window.onload=()=>location.replace("/?next="+Math.random())</script>`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := previewService(t)
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			var signedOut, redirect, slow, popupBlocked atomic.Bool
			var requests, tiles, beats, navigations atomic.Int32
			var firstBeat, lastBeat atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" || !strings.HasSuffix(r.Host, ".preview.test") || r.Header.Get("X-Forwarded-Proto") != "https" ||
					r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("non-anonymous request")
				}
				w.Header().Set("Set-Cookie", "forbidden=yes")
				switch r.URL.Path {
				case "/ready":
					w.WriteHeader(204)
				case "/", "/home":
					navigations.Add(1)
					if tc.name == "same-origin" && r.URL.Path == "/" {
						http.Redirect(w, r, "/home", 302)
						return
					}
					if tc.name == "private-redirect" {
						http.Redirect(w, r, "http://[::1]:9222/", 302)
						return
					}
					if tc.name == "endless-document" {
						w.Header().Set("Content-Type", "text/html")
						w.(http.Flusher).Flush()
						<-r.Context().Done()
						return
					}
					w.Header().Set("Content-Type", "text/html")
					fmt.Fprint(w, tc.page)
				case "/data":
					fmt.Fprint(w, "Account data received")
				case "/heartbeat":
					now := time.Now().UnixMilli()
					firstBeat.CompareAndSwap(0, now)
					lastBeat.Store(now)
					fmt.Fprintf(w, "Received %d updates", beats.Add(1))
				case "/welcome":
					navigations.Add(1)
					w.Header().Set("Content-Type", "text/html")
					fmt.Fprint(w, startPage+`<h1>Welcome home</h1><style>body{background:teal}</style>`)
				case "/tile", "/delay", "/large":
					tiles.Add(1)
					w.Header().Set("Content-Type", "image/png")
					if r.URL.Path == "/delay" {
						select {
						case <-r.Context().Done():
							return
						case <-time.After(1500 * time.Millisecond):
						}
					}
					_, _ = w.Write(small.Bytes())
					if r.URL.Path == "/large" {
						_, _ = w.Write(make([]byte, 2<<20))
					}
				case "/favicon.ico":
					if tc.name != "fallback" {
						http.NotFound(w, r)
						return
					}
					w.Header().Set("Content-Type", "application/octet-stream")
					_, _ = w.Write(ico)
				case "/icon.svg":
					w.Header().Set("Content-Type", "image/svg+xml")
					fmt.Fprint(w, icon)
				case "/style.css":
					w.Header().Set("Content-Type", "text/css")
					fmt.Fprint(w, "body { margin: 8%; font: 36px sans-serif; background: midnightblue; color: linen }")
				case "/popup-blocked":
					popupBlocked.Store(true)
				case "/signed-out":
					signedOut.Store(true)
					fmt.Fprint(w, "ok")
				case "/slow":
					slow.Store(true)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				case "/redirect":
					redirect.Store(true)
					http.Redirect(w, r, "http://127.0.0.1:9222/", 302)
				case "/download":
					w.Header().Set("Content-Disposition", "attachment")
					fmt.Fprint(w, "download")
				default:
					t.Error("unexpected subresource, window or worker")
				}
			}))
			defer server.Close()
			s.Runtime.(*guest).address = server.Listener.Addr().String()
			s.Previews = captureFunc(func(ctx context.Context, origin, health string, dial func(context.Context) (net.Conn, error)) ([]byte, []byte, error) {
				return apppreview.Capture(ctx, origin, health, dial, launch)
			})
			d := publishPort(t, s, "t", "main")
			j, err := s.claimPreview(ctx)
			require.NoError(t, err)
			start := time.Now()
			shot, logo, err := s.capturePreview(ctx, j)
			took := time.Since(start)
			t.Logf("elapsed=%v screenshot=%d icon=%d", took.Round(time.Millisecond), len(shot), len(logo))
			require.Less(t, took, 18*time.Second)
			if tc.wantShot {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, tc.wantShot, len(shot) > 0)
			require.Equal(t, tc.wantIcon, len(logo) > 0)
			if tc.name == "hostile" {
				require.True(t, signedOut.Load() && redirect.Load() && slow.Load() && popupBlocked.Load())
			}
			// One health request from publishing preceded this capture.
			t.Logf("capture GETs=%d images=%d updates=%d navigations=%d", requests.Load()-1, tiles.Load(), beats.Load(), navigations.Load())
			require.LessOrEqual(t, requests.Load()-1, int32(80))
			switch tc.name {
			case "after-load", "script-navigation":
				decoded, err := png.Decode(bytes.NewReader(shot))
				require.NoError(t, err)
				require.Equal(t, color.RGBA{G: 128, B: 128, A: 255}, color.RGBAModel.Convert(decoded.At(620, 360)))
				if tc.name == "script-navigation" {
					require.EqualValues(t, 2, navigations.Load())
				}
			case "script-loop":
				require.EqualValues(t, 5, navigations.Load())
			case "many-images":
				require.EqualValues(t, 78, tiles.Load())
			case "byte-limit":
				require.EqualValues(t, 4, tiles.Load())
			case "slow-images":
				require.Positive(t, tiles.Load())
				require.Less(t, tiles.Load(), int32(12))
			case "never-quiet":
				require.Greater(t, beats.Load(), int32(5))
				require.Greater(t, lastBeat.Load()-firstBeat.Load(), int64(3000))
				require.Less(t, lastBeat.Load()-firstBeat.Load(), int64(4750))
			}
			require.NoError(t, s.finishPreview(ctx, j, shot, logo))
			current, err := s.Status(ctx, "t", "main")
			require.NoError(t, err)
			require.Equal(t, d.Active, current.Active)
			require.True(t, current.Published)
			for kind, b := range map[string][]byte{"preview": shot, "icon": logo} {
				if len(b) == 0 {
					continue
				}
				require.True(t, strings.HasPrefix(string(b), "\x89PNG\r\n\x1a\n"))
				if dir := os.Getenv("EVS_TEST_PREVIEW_OUTPUT"); dir != "" {
					require.NoError(t, os.WriteFile(filepath.Join(dir, tc.name+"-"+kind+".png"), b, 0600))
				}
			}
		})
	}
}

type commandPipe struct {
	io.ReadCloser
	io.WriteCloser
	cmd *exec.Cmd
}

func (p *commandPipe) Close() error {
	p.WriteCloser.Close()
	p.ReadCloser.Close()
	return p.cmd.Wait()
}
