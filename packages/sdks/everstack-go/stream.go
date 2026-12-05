package everstack

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
)

// Stream provides an iterator over server-sent events of type T.
type Stream[T any] struct {
	ctx     context.Context
	body    io.ReadCloser
	scanner *bufio.Scanner
	current T
	err     error
	done    bool
	mode    streamMode
}

// maxEventSize bounds one SSE line. A streamed response ends with the whole
// response object on one line, which for a long reply is far larger than
// bufio.Scanner's default 64 KiB limit.
const maxEventSize = 32 << 20

type streamMode int

const (
	unwrappedStream streamMode = iota
	nativeStream
	chatStream
)

func newStream[T any](ctx context.Context, t *Transport, method, path string, body any, modes ...streamMode) (*Stream[T], error) {
	rc, err := t.StreamRaw(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 0, 64<<10), maxEventSize)
	mode := unwrappedStream
	if len(modes) > 0 {
		mode = modes[0]
	}
	return &Stream[T]{
		ctx:     ctx,
		mode:    mode,
		body:    rc,
		scanner: scanner,
	}, nil
}

// Next advances to the next event. Returns false when the stream is exhausted or an error occurs.
func (s *Stream[T]) Next() bool {
	if s.done {
		return false
	}
	for s.scanner.Scan() {
		line := strings.TrimSpace(s.scanner.Text())
		var data string
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		} else if strings.HasPrefix(line, "{") {
			data = line
		} else {
			continue
		}
		if data == "" {
			continue
		}

		if data == "[DONE]" {
			s.done = true
			return false
		}

		normalized, err := normalizeFrame([]byte(data), 200, s.mode != nativeStream)
		if err == nil && s.mode == chatStream {
			normalized, err = normalizeChatChunk(normalized)
		}
		if err != nil {
			s.err = err
			s.done = true
			return false
		}
		var v T
		if err := json.Unmarshal(normalized, &v); err != nil {
			s.err = err
			s.done = true
			return false
		}
		s.current = v
		return true
	}
	if err := s.scanner.Err(); err != nil {
		s.err = err
	}
	// A cancelled caller context can surface as a clean EOF on the body;
	// report the cancellation instead of a normally finished stream.
	if ctxErr := s.ctx.Err(); ctxErr != nil {
		s.err = ctxErr
	}
	s.done = true
	return false
}

// Current returns the most recently decoded event.
func (s *Stream[T]) Current() T {
	return s.current
}

// Err returns the first error encountered during iteration.
func (s *Stream[T]) Err() error {
	return s.err
}

// Close releases the underlying connection.
func (s *Stream[T]) Close() error {
	if s.body != nil {
		return s.body.Close()
	}
	return nil
}

// normalizeChatChunk converts the SSE-off full completion into one chunk.
func normalizeChatChunk(data []byte) ([]byte, error) {
	var frame map[string]json.RawMessage
	if err := json.Unmarshal(data, &frame); err != nil {
		return nil, err
	}
	if string(frame["object"]) != `"chat.completion"` {
		return data, nil
	}
	frame["object"] = json.RawMessage(`"chat.completion.chunk"`)
	var choices []map[string]json.RawMessage
	if err := json.Unmarshal(frame["choices"], &choices); err != nil {
		return nil, err
	}
	for _, choice := range choices {
		delta, err := messageToDelta(choice["message"])
		if err != nil {
			return nil, err
		}
		choice["delta"] = delta
		delete(choice, "message")
	}
	converted, err := json.Marshal(choices)
	if err != nil {
		return nil, err
	}
	frame["choices"] = converted
	return json.Marshal(frame)
}

// messageToDelta turns a full message into a delta, numbering its tool calls
// the way a streamed delta does.
func messageToDelta(message json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if len(message) == 0 || string(message) == "null" {
		return json.RawMessage(`{}`), nil
	}
	if err := json.Unmarshal(message, &fields); err != nil {
		return nil, err
	}
	raw, ok := fields["tool_calls"]
	if !ok || string(raw) == "null" {
		return message, nil
	}
	var calls []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil, err
	}
	for i, call := range calls {
		if _, has := call["index"]; !has {
			call["index"] = json.RawMessage(strconv.Itoa(i))
		}
	}
	numbered, err := json.Marshal(calls)
	if err != nil {
		return nil, err
	}
	fields["tool_calls"] = numbered
	return json.Marshal(fields)
}
