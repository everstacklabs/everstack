package apppreview

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

func lifecycleFrame(name, loader string) string {
	return fmt.Sprintf(`{"method":"Page.lifecycleEvent","sessionId":"s","params":{"frameId":"frame","loaderId":%q,"name":%q,"timestamp":1}}`, loader, name) + "\x00"
}

func fetchFrame(id, kind, path string) string {
	return fmt.Sprintf(`{"method":"Fetch.requestPaused","sessionId":"s","params":{"requestId":%q,"frameId":"frame","resourceType":%q,"request":{"method":"GET","url":%q}}}`,
		id, kind, testOrigin+path) + "\x00"
}

// A pipe already showing one document, and the browser's end of it.
func settlingPipe(t *testing.T, handler http.HandlerFunc) (*pipe, net.Conn) {
	t.Helper()
	local, browser := net.Pipe()
	t.Cleanup(func() { local.Close(); browser.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	t.Cleanup(cancel)
	p := newPipe(ctx, local, testReader(t, handler))
	p.session, p.mainFrame, p.loader, p.document = "s", "frame", "first", true
	p.captureBy = time.Now().Add(9 * time.Second)
	return p, browser
}

func TestRequestsAfterLoadAreAnsweredBeforeCapture(t *testing.T) {
	p, browser := settlingPipe(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "account data") })
	replies := make(chan string, 1)
	go func() {
		io.WriteString(browser, lifecycleFrame("load", "first"))
		time.Sleep(quietPeriod / 2)
		io.WriteString(browser, fetchFrame("late", "Fetch", "/data"))
		b := make([]byte, 4096)
		n, _ := browser.Read(b)
		replies <- string(b[:n])
	}()
	started := time.Now()
	_, err := p.wait(0)
	require.NoError(t, err)
	require.Contains(t, <-replies, "Fetch.fulfillRequest")
	// The answer restarts the quiet period. It does not wait for the cap.
	require.GreaterOrEqual(t, time.Since(started), quietPeriod*3/2)
	require.Less(t, time.Since(started), maxSettle)
}

func TestCancelledRequestDoesNotLoseThePicture(t *testing.T) {
	p, browser := settlingPipe(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "data") })
	go func() {
		io.WriteString(browser, lifecycleFrame("load", "first")+fetchFrame("gone", "Fetch", "/data"))
		b := make([]byte, 4096)
		n, _ := browser.Read(b)
		var sent struct{ ID int }
		_ = json.Unmarshal(b[:n-1], &sent)
		fmt.Fprintf(browser, `{"id":%d,"sessionId":"s","error":{"code":-32602,"message":"Invalid InterceptionId."}}`+"\x00", sent.ID)
	}()
	_, err := p.wait(0)
	require.NoError(t, err)
	require.True(t, p.loaded)
}

func TestBusyPageIsCapturedAtTheCap(t *testing.T) {
	p, browser := settlingPipe(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "beat") })
	go io.Copy(io.Discard, browser)
	go func() {
		// Repeated load events must not extend the first one's cap.
		for i := 0; ; i++ {
			frame := fetchFrame(fmt.Sprint(i), "Fetch", "/beat")
			if i%5 == 0 {
				frame = lifecycleFrame("load", "first")
			}
			if _, err := io.WriteString(browser, frame); err != nil {
				return
			}
			time.Sleep(quietPeriod / 4)
		}
	}()
	started := time.Now()
	_, err := p.wait(0)
	require.NoError(t, err)
	require.InDelta(t, maxSettle.Seconds(), time.Since(started).Seconds(), 1)
}

func TestLoadOfAnotherDocumentIsIgnored(t *testing.T) {
	p, browser := settlingPipe(t, func(http.ResponseWriter, *http.Request) {})
	p.captureBy = time.Now().Add(time.Second)
	go io.WriteString(browser, lifecycleFrame("load", "stale")+lifecycleFrame("firstPaint", "stale"))
	_, err := p.wait(0)
	require.NoError(t, err)
	require.False(t, p.loaded || p.painted)
}

func TestScriptNavigationsStayOnOriginAndBounded(t *testing.T) {
	served := 0
	p, _ := settlingPipe(t, func(w http.ResponseWriter, _ *http.Request) {
		served++
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<h1>Next</h1>")
	})
	navigate := func(url string) error {
		_, err := p.respond(json.RawMessage(`{"requestId":"n","frameId":"frame","resourceType":"Document","request":{"method":"GET","url":"` + url + `"}}`))
		return err
	}
	p.loaded, p.painted = true, true
	require.NoError(t, navigate(testOrigin+"/next"))
	// The old page's load and paint must not vouch for the new document.
	require.False(t, p.loaded || p.painted || p.loader != "")
	for range maxRedirects - 1 {
		require.NoError(t, navigate(testOrigin+"/next"))
	}
	require.ErrorIs(t, navigate(testOrigin+"/next"), errLimit)
	require.Equal(t, maxRedirects, served)

	for _, url := range []string{"https://other.example/", "http://127.0.0.1:9222/", "https://[::1]/", strings.Replace(testOrigin, "https", "http", 1) + "/"} {
		p, _ := settlingPipe(t, func(http.ResponseWriter, *http.Request) { t.Error("off-origin navigation reached the guest") })
		_, err := p.respond(json.RawMessage(`{"requestId":"n","frameId":"frame","resourceType":"Document","request":{"method":"GET","url":"` + url + `"}}`))
		require.ErrorIs(t, err, errBlocked)
	}
}

func TestNothingIsFetchedOnceThePictureIsDue(t *testing.T) {
	p, _ := settlingPipe(t, func(http.ResponseWriter, *http.Request) { t.Error("late request reached the guest") })
	image := json.RawMessage(`{"requestId":"i","frameId":"frame","resourceType":"Image","request":{"method":"GET","url":"` + testOrigin + `/i"}}`)
	p.frozen = true
	reply, err := p.respond(image)
	require.NoError(t, err)
	require.IsType(t, proto.FetchFailRequest{}, reply)
	p.frozen, p.captureBy = false, time.Now()
	reply, err = p.respond(image)
	require.NoError(t, err)
	require.IsType(t, proto.FetchFailRequest{}, reply)
}
