package apppreview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"

	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

// Chrome's --remote-debugging-pipe uses NUL-delimited JSON. Use Rod's
// protocol types with a bounded synchronous reader: no debug logging,
// unbounded queues, panics on malformed input or concurrent request handlers.
type pipe struct {
	ctx              context.Context
	stream           io.Writer
	frames           *bufio.Scanner
	seq              int
	session          proto.TargetSessionID
	reader           *originReader
	mainFrame        proto.PageFrameID
	document, loaded bool
	paused           int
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
	return &pipe{ctx: ctx, stream: stream, frames: frames, reader: reader}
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

func (p *pipe) wait(id int) ([]byte, error) {
	for p.ctx.Err() == nil && p.frames.Scan() {
		var m struct {
			ID                    int
			SessionID             proto.TargetSessionID
			Method                string
			Params, Result, Error json.RawMessage
		}
		if json.Unmarshal(p.frames.Bytes(), &m) != nil || len(m.Error) > 0 {
			return nil, errCapture
		}
		if m.ID != 0 {
			if m.ID == id {
				return m.Result, nil
			}
			continue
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
		case "Page.loadEventFired":
			if p.document {
				p.loaded = true
				if id == 0 {
					return nil, nil
				}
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
		}
	}
	return nil, errCapture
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
	if p.paused > maxRequests || p.reader.requests >= maxRequests || p.reader.remaining.Load() <= 0 ||
		e.FrameID != p.mainFrame || e.Request.Method != "GET" {
		return deny, nil
	}
	switch e.ResourceType {
	case "Document":
		// Only the initial navigation and its server-side redirects.
		if p.document {
			return nil, errBlocked
		}
	case "Stylesheet", "Script", "Image", "Font", "XHR", "Fetch":
		if !p.document {
			return deny, nil
		}
	default:
		return deny, nil
	}
	res, err := p.reader.get(p.ctx, e.Request.URL, maxResource)
	if err != nil {
		if e.ResourceType == "Document" {
			return nil, err
		}
		return deny, nil
	}
	if e.ResourceType == "Document" && res.location == "" {
		kind, _, err := mime.ParseMediaType(res.mime)
		if err != nil || (kind != "text/html" && kind != "application/xhtml+xml") || len(res.body) == 0 {
			return nil, errBlocked
		}
		p.document = true
	}
	return res.response(e.RequestID), nil
}
