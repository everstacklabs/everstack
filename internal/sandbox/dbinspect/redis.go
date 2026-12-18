package dbinspect

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxKeyBytes = 1024
	// Redis COUNT is a hint. Accept some overshoot, with a hard page cap.
	maxScanPage = 100
)

func validCursor(s string) bool {
	if len(s) > 20 {
		return false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return err == nil && strconv.FormatUint(n, 10) == s
}

func validKey(s string) bool {
	if len(s) == 0 || len(s) > base64.RawURLEncoding.EncodedLen(maxKeyBytes) {
		return false
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && base64.RawURLEncoding.EncodeToString(key) == s
}

func inspectRedis(r io.Reader, w io.Writer, req Request) (Result, error) {
	// AUTH on a fresh connection leaves Redis in database 0.
	c := redisConn{bufio.NewReader(r), w}
	switch req.Action {
	case "probe":
		if c.send("PING") != nil || !c.expect('+', "PONG") {
			return Result{}, ErrUnavailable
		}
		return result(), nil
	case "keys":
		return c.keys(req.Cursor)
	case "value":
		key, _ := base64.RawURLEncoding.DecodeString(req.Key) // validated before authentication
		return c.value(string(key))
	default:
		return Result{}, ErrInvalid
	}
}

func (c *redisConn) keys(cursor string) (Result, error) {
	if cursor == "" {
		cursor = "0"
	}
	if c.send("SCAN", cursor, "COUNT", strconv.Itoa(maxRows)) != nil || !c.expect('*', "2") {
		return Result{}, ErrUnavailable
	}
	next, remaining, err := c.bulk(20)
	if err != nil || remaining != 0 || !validCursor(string(next)) {
		return Result{}, ErrUnavailable
	}
	count, err := c.number('*')
	if err != nil || count < 0 {
		return Result{}, ErrUnavailable
	}
	out := result("Key", "Token")
	if string(next) != "0" {
		out.NextCursor = string(next)
	}
	out.Truncated = count > maxScanPage
	for range min(count, maxScanPage) {
		key, remaining, err := c.bulk(maxKeyBytes)
		if err != nil {
			return Result{}, ErrUnavailable
		}
		// Never present a partial token that would target a different key.
		// Empty keys have no distinct token in the optional request field.
		if remaining != 0 || len(key) == 0 {
			out.Truncated = true
			if remaining > 32<<10 {
				break
			}
			if remaining != 0 {
				if _, err := io.CopyN(io.Discard, c.r, remaining); err != nil || !c.endBulk() {
					return Result{}, ErrUnavailable
				}
			}
			continue
		}
		label := string(key)
		if !utf8.Valid(key) || strings.IndexFunc(label, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			label = strconv.QuoteToASCII(label)
		}
		label, cut := preview([]byte(label))
		out.Truncated = out.Truncated || cut
		out.Rows = append(out.Rows, []*string{cell(label), cell(base64.RawURLEncoding.EncodeToString(key))})
	}
	return out, nil
}

func (c *redisConn) value(key string) (Result, error) {
	if c.send("TYPE", key) != nil {
		return Result{}, ErrUnavailable
	}
	kind, err := c.line('+')
	if err != nil {
		return Result{}, ErrUnavailable
	}
	if kind == "none" {
		return Result{}, ErrNotFound
	}
	if c.send("TTL", key) != nil {
		return Result{}, ErrUnavailable
	}
	ttl, err := c.number(':')
	if err != nil || ttl < -2 {
		return Result{}, ErrUnavailable
	}
	if ttl == -2 {
		return Result{}, ErrNotFound
	}
	sample, cut, err := c.sample(kind, key)
	if err != nil {
		return Result{}, err
	}
	out := result("Type", "TTL", "Value")
	out.Rows = append(out.Rows, []*string{cell(kind), cell(strconv.FormatInt(ttl, 10)), cell(sample)})
	out.Truncated = cut
	return out, nil
}

// Read one example, never a complete collection. Only Redis strings support a
// server-side byte range. For collections we can abandon the single-use socket
// as soon as the first oversized member exceeds the preview budget.
func (c *redisConn) sample(kind, key string) (string, bool, error) {
	var args []string
	var separator string
	switch kind {
	case "string":
		args = []string{"GETRANGE", key, "0", strconv.Itoa(maxCellBytes)}
	case "list":
		args = []string{"LINDEX", key, "0"}
	case "set":
		args = []string{"SRANDMEMBER", key}
	case "hash":
		args = []string{"HRANDFIELD", key, "1", "WITHVALUES"}
		separator = " = "
	case "zset":
		args = []string{"ZRANGE", key, "0", "0", "WITHSCORES"}
		separator = " @ "
	case "stream":
		// One stream entry can itself contain an unbounded number of fields.
		if c.send("XLEN", key) != nil {
			return "", false, ErrUnavailable
		}
		n, err := c.number(':')
		if err != nil || n < 0 {
			return "", false, ErrUnavailable
		}
		if n == 1 {
			return "1 entry", false, nil
		}
		return strconv.FormatInt(n, 10) + " entries", false, nil
	default:
		return "", false, ErrUnavailable
	}
	if c.send(args...) != nil {
		return "", false, ErrUnavailable
	}
	if separator != "" {
		n, err := c.number('*')
		if err != nil || (n != 0 && n != 2) {
			return "", false, ErrUnavailable
		}
		if n == 0 {
			return "", false, ErrNotFound
		}
	}
	data, remaining, err := c.bulk(maxCellBytes + 1)
	if err != nil {
		return "", false, err
	}
	if separator != "" && remaining == 0 && len(data) <= maxCellBytes {
		v, rest, err := c.bulk(maxCellBytes + 1)
		if err != nil {
			return "", false, err
		}
		data = append(append(data, separator...), v...)
		remaining = rest
	}
	s, cut := preview(data)
	return s, cut || remaining != 0, nil
}

// Decode only the RESP2 shapes used above. Untrusted lengths never size a
// buffer or drive unbounded recursion, even on protocol or engine errors.
type redisConn struct {
	r *bufio.Reader
	w io.Writer
}

func (c *redisConn) send(args ...string) error {
	b := fmt.Appendf(nil, "*%d\r\n", len(args))
	for _, arg := range args {
		b = fmt.Appendf(b, "$%d\r\n%s\r\n", len(arg), arg)
	}
	if n, err := c.w.Write(b); err != nil || n != len(b) {
		return ErrUnavailable
	}
	return nil
}

func (c *redisConn) line(prefix byte) (string, error) {
	b, err := c.r.ReadSlice('\n')
	if err != nil || len(b) < 4 || len(b) > 128 || b[0] != prefix || b[len(b)-2] != '\r' {
		return "", ErrUnavailable
	}
	return string(b[1 : len(b)-2]), nil
}

func (c *redisConn) expect(prefix byte, want string) bool {
	got, err := c.line(prefix)
	return err == nil && got == want
}

func (c *redisConn) number(prefix byte) (int64, error) {
	s, err := c.line(prefix)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != s {
		return 0, ErrUnavailable
	}
	return n, nil
}

// A positive remaining length leaves the payload tail and CRLF unread.
func (c *redisConn) bulk(limit int64) (data []byte, remaining int64, err error) {
	n, err := c.number('$')
	if err != nil || n < -1 {
		return nil, 0, ErrUnavailable
	}
	if n == -1 {
		return nil, 0, ErrNotFound
	}
	data = make([]byte, min(n, limit))
	remaining = n - int64(len(data))
	if _, err := io.ReadFull(c.r, data); err != nil || (remaining == 0 && !c.endBulk()) {
		return nil, 0, ErrUnavailable
	}
	return data, remaining, nil
}

func (c *redisConn) endBulk() bool {
	var end [2]byte
	_, err := io.ReadFull(c.r, end[:])
	return err == nil && end == [2]byte{'\r', '\n'}
}
