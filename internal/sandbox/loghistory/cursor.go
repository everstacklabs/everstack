package loghistory

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// Cursor is a keyset position: the (ts, block_id, seq) of the last row of a
// page. It is opaque to clients.
type Cursor struct {
	TS      time.Time
	BlockID string
	Seq     uint32
}

type cursorWire struct {
	T int64  `json:"t"`
	B string `json:"b"`
	S uint32 `json:"s"`
}

// ErrBadCursor is returned for a cursor that does not decode.
var ErrBadCursor = errors.New("invalid cursor")

// Encode returns the opaque string form.
func (c Cursor) Encode() string {
	raw, _ := json.Marshal(cursorWire{T: c.TS.UnixNano(), B: c.BlockID, S: c.Seq})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeCursor parses an opaque cursor.
func DecodeCursor(s string) (*Cursor, error) {
	if len(s) > 600 {
		return nil, ErrBadCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadCursor
	}
	var w cursorWire
	if err := json.Unmarshal(raw, &w); err != nil || w.T <= 0 || w.B == "" || len(w.B) > 64 {
		return nil, ErrBadCursor
	}
	return &Cursor{TS: time.Unix(0, w.T).UTC(), BlockID: w.B, Seq: w.S}, nil
}

// CursorOf returns the cursor positioned at r.
func CursorOf(r Row) Cursor {
	return Cursor{TS: r.TS, BlockID: r.BlockID, Seq: r.Seq}
}

// less orders rows by (ts, block_id, seq).
func less(a, b Cursor) bool {
	if !a.TS.Equal(b.TS) {
		return a.TS.Before(b.TS)
	}
	if a.BlockID != b.BlockID {
		return a.BlockID < b.BlockID
	}
	return a.Seq < b.Seq
}
