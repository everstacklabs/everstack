package apppreview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/url"
	"time"

	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

const (
	quietPeriod = 500 * time.Millisecond
	maxSettle   = 4 * time.Second
)

// Chrome's --remote-debugging-pipe uses NUL-delimited JSON. The scanner
// hands off one bounded frame at a time so a quiet page need not produce
// another event before we take its picture. All CDP writes, page state and
// guest requests stay on the calling goroutine.
type pipe struct {
	ctx                       context.Context
	stream                    io.Writer
	frames                    <-chan []byte
	seq                       int
	session                   proto.TargetSessionID
	reader                    *originReader
	mainFrame                 proto.PageFrameID
	loader                    proto.NetworkLoaderID
	document, loaded, painted bool
	captureBy, quietAt        time.Time
	frozen                    bool
	paused                    int
}

func newPipe(ctx context.Context, stream io.ReadWriter, reader *originReader) *pipe {
	frames := bufio.NewScanner(io.LimitReader(stream, 16<<20))
	frames.Buffer(nil, 7<<20) // base64 of the largest permitted screenshot
	frames.Split(func(b []byte, eof bool) (int, []byte, error) {
		if i := bytes.IndexByte(b, 0); i >= 0 {
			return i + 1, b[:i], nil
		}
		if eof && len(b) > 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	messages := make(chan []byte)
	go func() {
		defer close(messages)
		for frames.Scan() {
			select {
			case messages <- bytes.Clone(frames.Bytes()):
			case <-ctx.Done():
				return
			}
		}
	}()
	return &pipe{ctx: ctx, stream: stream, frames: messages, reader: reader}
}

func (p *pipe) GetSessionID() proto.TargetSessionID { return p.session }

func (p *pipe) send(session, method string, params any) (int, error) {
	p.seq++
	b, err := json.Marshal(cdp.Request{ID: p.seq, SessionID: session, Method: method, Params: params})
	if err != nil || p.ctx.Err() != nil {
		return 0, errCapture
	}
	if n, err := p.stream.Write(append(b, 0)); err != nil || n != len(b)+1 {
		return 0, errCapture
	}
	return p.seq, nil
}

// Call implements proto.Client. Only one foreground command is outstanding.
// Fetch replies must be sent while Page.navigate itself is still pending.
func (p *pipe) Call(_ context.Context, session, method string, params any) ([]byte, error) {
	id, err := p.send(session, method, params)
	if err != nil {
		return nil, err
	}
	return p.wait(id)
}

// ID zero has no outstanding foreground command. Pump the same events and
// answer Fetch requests until load plus a quiet period or the hard deadline.
func (p *pipe) wait(id int) ([]byte, error) {
	var alarm *time.Timer
	var timeout <-chan time.Time
	if id == 0 {
		alarm = time.NewTimer(time.Until(p.captureBy))
		defer alarm.Stop()
		timeout = alarm.C
	}
	for {
		if alarm != nil {
			until := p.captureBy
			if p.loaded && p.quietAt.Before(until) {
				until = p.quietAt
			}
			if !time.Now().Before(until) {
				return nil, nil
			}
			alarm.Reset(time.Until(until))
		}
		var raw []byte
		select {
		case <-p.ctx.Done():
			return nil, errCapture
		case <-timeout:
			return nil, nil
		case raw = <-p.frames:
		}
		var m struct {
			ID                    int
			SessionID             proto.TargetSessionID
			Method                string
			Params, Result, Error json.RawMessage
		}
		if json.Unmarshal(raw, &m) != nil {
			return nil, errCapture
		}
		// A page may cancel a request while we are answering it. Chrome then
		// rejects that answer, which says nothing about the page itself.
		if m.ID != 0 && m.ID != id {
			continue
		}
		if len(m.Error) > 0 {
			return nil, errCapture
		}
		if m.ID != 0 {
			return m.Result, nil
		}
		if m.SessionID != p.session || p.session == "" {
			continue
		}
		var reply proto.Request
		switch m.Method {
		case "Fetch.requestPaused":
			var err error
			reply, err = p.respond(m.Params)
			if err != nil {
				return nil, err
			}
		case "Page.frameNavigated":
			var e proto.PageFrameNavigated
			if json.Unmarshal(m.Params, &e) != nil || e.Frame == nil {
				return nil, errCapture
			}
			if e.Frame.ID == p.mainFrame && p.document {
				if !p.validFrame(e.Frame) || p.loader != "" {
					return nil, errBlocked
				}
				p.loader = e.Frame.LoaderID
			}
		case "Page.lifecycleEvent":
			var e proto.PageLifecycleEvent
			if json.Unmarshal(m.Params, &e) != nil {
				return nil, errCapture
			}
			if e.FrameID == p.mainFrame && p.loader != "" && e.LoaderID == p.loader {
				p.lifecycle(e.Name)
			}
		case "Page.javascriptDialogOpening":
			reply = proto.PageHandleJavaScriptDialog{Accept: false}
		case "Target.attachedToTarget", "Page.fileChooserOpened", "Inspector.targetCrashed":
			return nil, errBlocked
		}
		if reply != nil {
			if _, err := p.send(string(p.session), reply.ProtoReq(), reply); err != nil {
				return nil, err
			}
			p.quietAt = time.Now().Add(quietPeriod)
		}
	}
}

func (p *pipe) validFrame(frame *proto.PageFrame) bool {
	u, err := url.Parse(frame.URL)
	return err == nil && p.reader.allowed(u) && frame.ID == p.mainFrame &&
		frame.LoaderID != "" && frame.UnreachableURL == ""
}

func (p *pipe) lifecycle(name proto.PageLifecycleEventName) {
	switch name {
	case proto.PageLifecycleEventNameFirstPaint, proto.PageLifecycleEventNameFirstContentfulPaint:
		p.painted = true
	case proto.PageLifecycleEventNameLoad:
		now := time.Now()
		p.loaded = true
		p.quietAt = now.Add(quietPeriod)
		// Neither perpetual activity nor a series of navigations can
		// push back the first load's cap or consume the screenshot budget.
		if cap := now.Add(maxSettle); cap.Before(p.captureBy) {
			p.captureBy = cap
		}
	}
}

func (p *pipe) respond(raw json.RawMessage) (proto.Request, error) {
	// Deliberately ignore request headers, bodies and initiator metadata.
	var e struct {
		RequestID    proto.FetchRequestID
		FrameID      proto.PageFrameID
		ResourceType string
		Request      struct{ URL, Method string }
	}
	if json.Unmarshal(raw, &e) != nil || e.RequestID == "" || len(e.RequestID) > 256 {
		return nil, errBlocked
	}
	deny := proto.FetchFailRequest{RequestID: e.RequestID, ErrorReason: proto.NetworkErrorReasonBlockedByClient}
	// Exhaustion stops traffic, not the screenshot of the document we
	// already rendered. Keep answering paused requests until capture.
	p.paused++
	if p.frozen || p.paused > maxRequests || p.reader.requests >= maxRequests || p.reader.remaining.Load() <= 0 ||
		e.FrameID != p.mainFrame || e.Request.Method != "GET" {
		return deny, nil
	}
	switch e.ResourceType {
	case "Document":
		// The first request after a completed HTML response is a new
		// navigation. HTTP redirects already consumed a hop in get().
		if p.document {
			if err := p.reader.redirect(); err != nil {
				return nil, err
			}
		}
	case "Stylesheet", "Script", "Image", "Font", "XHR", "Fetch":
		if !p.document {
			return deny, nil
		}
	default:
		return deny, nil
	}
	// Serial guest reads have a shared cutoff. A slow image cannot
	// spend the time reserved for the screenshot and its validation.
	if !time.Now().Before(p.captureBy) {
		return deny, nil
	}
	ctx, cancel := context.WithDeadline(p.ctx, p.captureBy)
	defer cancel()
	res, err := p.reader.get(ctx, e.Request.URL, maxResource)
	if err != nil {
		if e.ResourceType == "Document" {
			return nil, err
		}
		return deny, nil
	}
	if e.ResourceType == "Document" {
		p.document, p.loaded, p.painted, p.loader = false, false, false, ""
		if res.location != "" {
			return res.response(e.RequestID), nil
		}
		kind, _, err := mime.ParseMediaType(res.mime)
		if err != nil || (kind != "text/html" && kind != "application/xhtml+xml") || len(res.body) == 0 {
			return nil, errBlocked
		}
		p.document = true
	}
	return res.response(e.RequestID), nil
}
