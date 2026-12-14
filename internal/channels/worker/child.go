package worker

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
	"github.com/everstacklabs/everstack/internal/channels/discord"
	"github.com/everstacklabs/everstack/internal/channels/slack"
	"github.com/everstacklabs/everstack/internal/channels/telegram"
)

const childArg = "channel-worker"

// Keep gateway capabilities and the child process provider in sync.
var platforms = map[ch.Platform]struct {
	factory ch.ConnectorFactory
	proxy   func(*connector) ch.Connector
}{
	ch.PlatformSlack:    {slack.Factory, func(c *connector) ch.Connector { return &slackProxy{&listingProxy{c}} }},
	ch.PlatformDiscord:  {discord.Factory, func(c *connector) ch.Connector { return &listingProxy{c} }},
	ch.PlatformTelegram: {telegram.Factory, func(c *connector) ch.Connector { return c }},
}

// Dispatch before CLI initialization. No customer data goes in argv,
// environment variables, logs or a listening TCP socket.
func Dispatch(args []string) bool {
	if len(args) != 1 {
		return false
	}
	switch args[0] {
	case childArg:
		output := os.Stdout
		os.Stdout = os.Stderr
		runChild(os.Stdin, output, func(cfg ch.ConnectorConfig, h ch.MessageHandler) (ch.Connector, error) {
			provider, ok := platforms[cfg.Platform]
			if !ok {
				return nil, ch.ErrConnectorConfig
			}
			return provider.factory(cfg, h)
		})
		return true
	case "channel-check":
		if err := checkSidecar(); err != nil {
			_, _ = os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	case "channel-supervisor":
		if serveSocket(os.Getenv("EVS_CHANNEL_SOCKET")) != nil {
			os.Exit(1)
		}
		return true
	}
	return false
}

func command(ctx context.Context) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, childArg)
	cmd.Env = []string{"GOMEMLIMIT=96MiB", "GOMAXPROCS=2", "GOTRACEBACK=none"}
	for _, key := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "HTTP_PROXY", "http_proxy"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	return cmd, nil
}

func runChild(r io.Reader, w io.Writer, factory ch.ConnectorFactory) {
	if !limitMemory() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.RWMutex
	var conn ch.Connector
	var initialized bool
	ready := make(chan struct{})
	var peer *pipe
	stopped := make(chan error, 1)
	peer = newPipe(ctx, r, w, func(ctx context.Context, q request) result {
		<-ready
		if q.Op == opInit && q.Config != nil {
			mu.Lock()
			if initialized {
				mu.Unlock()
				return failure(errUnavailable)
			}
			initialized = true
			mu.Unlock()
			callback := func(ctx context.Context, q request) error {
				ctx, done := context.WithTimeout(ctx, 5*time.Minute)
				defer done()
				return peer.call(ctx, q).err()
			}
			c, err := factory(*q.Config, func(ctx context.Context, msg ch.InboundMessage) error {
				return callback(ctx, request{Op: opMessage, In: &msg})
			})
			if err != nil {
				return failure(err)
			}
			if ic, ok := c.(interface{ SetInteractionHandler(ch.InteractionHandler) }); ok {
				ic.SetInteractionHandler(func(ctx context.Context, i ch.Interaction) error {
					return callback(ctx, request{Op: opAction, Action: &i})
				})
			}
			mu.Lock()
			conn = c
			mu.Unlock()
			go func() { stopped <- c.Start(ctx) }()
			return result{}
		}
		mu.RLock()
		c := conn
		mu.RUnlock()
		if c == nil {
			return failure(errUnavailable)
		}
		if q.Op == opStatus {
			select {
			case err := <-stopped:
				if err == nil {
					err = errors.New("connector exited")
				}
				return failure(err)
			default:
				return result{Status: c.Status()}
			}
		}
		return invoke(ctx, c, q)
	})
	close(ready)
	<-peer.ctx.Done()
	// Process exit closes all SDK sockets, even when a provider ignores Stop.
}

func invoke(ctx context.Context, c ch.Connector, q request) result {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var r result
	var err error
	switch q.Op {
	case opSend:
		r.Ref, err = c.Send(ctx, q.Room, q.Thread, *q.Out)
	case opTyping:
		err = c.SendTyping(ctx, q.Room)
	case opEdit:
		err = c.EditMessage(ctx, q.Room, q.Ref, *q.Out)
	case opList:
		l, ok := c.(ch.ChannelLister)
		if !ok {
			return failure(errUnavailable)
		}
		r.Channels, err = l.ListPlatformChannels(ctx)
	case opHistory:
		h, ok := c.(ch.HistoryFetcher)
		if !ok {
			return failure(errUnavailable)
		}
		r.History, err = h.FetchHistory(q.Room, q.Thread, q.Limit)
	default:
		return failure(errUnavailable)
	}
	if err != nil {
		return failure(err)
	}
	return r
}
