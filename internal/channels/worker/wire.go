// Package worker isolates each customer connection behind a private,
// full-duplex pipe. A provider can call back while a send is in flight.
package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
)

const frameLimit = 2 << 20
const callTimeout = 15 * time.Second

var errUnavailable = errors.New("channel worker unavailable")

type operation string

const (
	opInit    operation = "init"
	opStatus  operation = "status"
	opSend    operation = "send"
	opTyping  operation = "typing"
	opEdit    operation = "edit"
	opList    operation = "list"
	opHistory operation = "history"
	opMessage operation = "message"
	opAction  operation = "action"
)

func (op operation) forwardable() bool {
	switch op {
	case opSend, opTyping, opEdit, opList, opHistory:
		return true
	}
	return false
}

type request struct {
	Op                operation
	Config            *ch.ConnectorConfig `json:",omitempty"`
	Room, Thread, Ref string
	Limit             int
	Out               *ch.OutboundMessage `json:",omitempty"`
	In                *ch.InboundMessage  `json:",omitempty"`
	Action            *ch.Interaction     `json:",omitempty"`
}
type result struct {
	Ref              string
	Channels         []ch.PlatformChannel `json:",omitempty"`
	History          []ch.ContextMessage  `json:",omitempty"`
	Status           ch.ConnectorStatus
	Failed, Rejected bool
}

func (r result) err() error {
	if r.Rejected {
		return ch.ErrConnectorConfig
	}
	if r.Failed {
		return errUnavailable
	}
	return nil
}
func failure(err error) result {
	return result{Failed: err != nil, Rejected: errors.Is(err, ch.ErrConnectorConfig)}
}

type frame struct {
	ID      uint64
	Request *request `json:",omitempty"`
	Result  *result  `json:",omitempty"`
}

type pipe struct {
	ctx     context.Context
	cancel  context.CancelFunc
	out     chan []byte
	mu      sync.Mutex
	next    uint64
	pending map[uint64]chan result
}

func newPipe(ctx context.Context, r io.Reader, w io.Writer, handle func(context.Context, request) result) *pipe {
	ctx, cancel := context.WithCancel(ctx)
	p := &pipe{ctx: ctx, cancel: cancel, out: make(chan []byte, 8), pending: map[uint64]chan result{}}
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case data := <-p.out:
				if _, err := w.Write(data); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer cancel()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(nil, frameLimit)
		slots := make(chan struct{}, 16)
		for scanner.Scan() && ctx.Err() == nil {
			var f frame
			if json.Unmarshal(scanner.Bytes(), &f) != nil || f.ID == 0 || (f.Result == nil) == (f.Request == nil) {
				return
			}
			if f.Result != nil {
				p.mu.Lock()
				c := p.pending[f.ID]
				p.mu.Unlock()
				if c != nil {
					select {
					case c <- *f.Result:
					default:
					}
				}
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				return
			}
			go func() {
				defer func() {
					<-slots
					if recover() != nil {
						cancel()
					}
				}()
				reply := handle(ctx, *f.Request)
				if !p.enqueue(frame{ID: f.ID, Result: &reply}) {
					cancel()
				}
			}()
		}
	}()
	return p
}

func (p *pipe) enqueue(f frame) bool {
	b, err := json.Marshal(f)
	if err != nil || len(b) >= frameLimit {
		return false
	}
	select {
	case p.out <- append(b, '\n'):
		return true
	default:
		return false
	}
}

func (p *pipe) call(ctx context.Context, q request) result {
	c := make(chan result, 1)
	p.mu.Lock()
	if len(p.pending) >= 32 {
		p.mu.Unlock()
		return failure(errUnavailable)
	}
	p.next++
	id := p.next
	p.pending[id] = c
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, id); p.mu.Unlock() }()
	if ctx.Err() != nil || p.ctx.Err() != nil || !p.enqueue(frame{ID: id, Request: &q}) {
		return failure(errUnavailable)
	}
	select {
	case r := <-c:
		return r
	case <-ctx.Done():
	case <-p.ctx.Done():
	}
	return failure(errUnavailable)
}
