package firecracker

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"

	"github.com/coder/websocket"
)

// Keep in sync with the sandbox-agent HTTP control listener.
const guestAgentHTTPPort = "8080"

func dialGuestAgentWS(ctx context.Context, address, path, query, token string) (*websocket.Conn, *http.Response, error) {
	endpoint := url.URL{Scheme: "ws", Host: address, Path: path, RawQuery: query}
	dialer := net.Dialer{}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("guest agent redirects are forbidden")
		},
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
				// Keep the VM bearer on this VM's control listener.
				if target != address {
					return nil, errors.New("unexpected guest agent address")
				}
				return dialer.DialContext(ctx, network, address)
			},
		},
	}
	opts := &websocket.DialOptions{HTTPClient: client}
	if token != "" {
		opts.HTTPHeader = http.Header{"Authorization": {"Bearer " + token}}
	}
	return websocket.Dial(ctx, endpoint.String(), opts)
}
