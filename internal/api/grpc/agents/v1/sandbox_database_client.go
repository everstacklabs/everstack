package v1

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
)

// Only a CLI login can open this stream. In particular, a logged-in browser
// visiting an unrelated website cannot lend its cookies to the protocol.
func serveDatabaseClient(w http.ResponseWriter, r *http.Request, m *appservices.Manager, tenant, id string) {
	const prefix = "evs.database.v1."
	if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") ||
		len(r.Header.Values("Cookie")) != 0 || len(r.Header.Values("Origin")) != 0 || r.URL.RawQuery != "" || r.ContentLength != 0 {
		writeAppServiceError(w, appservices.ErrForbidden)
		return
	}
	protocol := r.Header.Get("Sec-WebSocket-Protocol")
	kind, ok := strings.CutPrefix(protocol, prefix)
	if !ok || appservices.Variable(kind) == "" || len(r.Header.Values("Sec-WebSocket-Protocol")) != 1 ||
		!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeJSONError(w, http.StatusBadRequest, "invalid database client protocol")
		return
	}
	err := m.WithClient(r.Context(), tenant, id, kind, func(ctx context.Context, welcome []byte, upstream net.Conn) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{protocol}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		if ws.Subprotocol() != protocol {
			return
		}
		startup, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = ws.Write(startup, websocket.MessageBinary, welcome)
		cancel()
		if err != nil {
			return
		}
		// Send the policy reason before cancellation tears down the socket.
		stream := ctx
		if m.ProductionRecheckInterval > 0 {
			stream = context.WithoutCancel(ctx)
		}
		downstream := websocket.NetConn(stream, ws, websocket.MessageBinary)
		ws.SetReadLimit(1 << 20) // NetConn resets the default. Bound each message.
		done := make(chan struct{}, 2)
		copyStream := func(dst, src net.Conn) {
			_, _ = io.Copy(dst, src)
			done <- struct{}{}
		}
		go copyStream(upstream, downstream)
		go copyStream(downstream, upstream)
		remaining := 2
		select {
		case <-ctx.Done():
		case <-done:
			remaining--
		}
		switch cause := context.Cause(ctx); {
		case errors.Is(cause, appservices.ErrForbidden):
			_ = ws.Close(websocket.StatusPolicyViolation, "Database access is no longer allowed.")
		case errors.Is(cause, appservices.ErrUnavailable):
			_ = ws.Close(websocket.StatusInternalError, "Could not verify database access.")
		}
		_ = ws.CloseNow()
		_ = upstream.Close()
		for range remaining {
			<-done
		}
		_ = downstream.Close()
	})
	if err != nil {
		writeAppServiceError(w, err)
	}
}
