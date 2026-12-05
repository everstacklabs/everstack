package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

const (
	maxForwards        = 256
	forwardDialTimeout = 5 * time.Second
	forwardIdleTimeout = 10 * time.Minute
)

func handleForward(ctx context.Context, guestIP func() string, slots chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		ports := query["port"]
		if err != nil || len(query) != 1 || len(ports) != 1 {
			http.Error(w, "expected a single port parameter", http.StatusBadRequest)
			return
		}
		port, err := strconv.ParseUint(ports[0], 10, 16)
		if err != nil || port == 0 {
			http.Error(w, "invalid port", http.StatusBadRequest)
			return
		}
		if port == httpListenPort {
			http.Error(w, "agent port cannot be forwarded", http.StatusForbidden)
			return
		}

		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "too many open forwards", http.StatusServiceUnavailable)
			return
		}

		app, err := dialForward(r.Context(), guestIP(), strconv.FormatUint(port, 10))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("nothing listening on port %d", port)})
			return
		}
		defer app.Close()

		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()

		stream := websocket.NetConn(ctx, ws, websocket.MessageBinary)
		relayForward(ctx, app, stream, forwardIdleTimeout)
		_ = app.Close()
		_ = stream.Close()
	}
}

func interfaceIPv4(name string) string {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok {
			if ip := network.IP.To4(); ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
				return ip.String()
			}
		}
	}
	return ""
}

func dialForward(ctx context.Context, guestIP, port string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, forwardDialTimeout)
	defer cancel()
	dialer := net.Dialer{}

	// Try the listener DNAT would reach before looking on loopback.
	hosts := []string{guestIP, "127.0.0.1", "::1"}
	var err error
	for _, host := range hosts {
		if host == "" {
			continue
		}
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return conn, err
		}
	}
	return nil, err
}

type forwardWriter struct {
	io.Writer
	activity chan<- struct{}
}

func (w forwardWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 {
		select {
		case w.activity <- struct{}{}:
		default:
		}
	}
	return n, err
}

func relayForward(ctx context.Context, app, stream net.Conn, idle time.Duration) {
	activity := make(chan struct{}, 1)
	done := make(chan struct{}, 2)
	copyTo := func(dst, src net.Conn) {
		_, _ = io.Copy(forwardWriter{dst, activity}, src)
		done <- struct{}{}
	}
	go copyTo(stream, app)
	go copyTo(app, stream)

	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		select {
		case <-activity:
			timer.Reset(idle)
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		case <-done:
			return
		}
	}
}
