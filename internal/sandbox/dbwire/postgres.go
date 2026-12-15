package dbwire

import (
	"bytes"
	"encoding/binary"
	"io"
	"regexp"

	"github.com/jackc/pgx/v5/pgproto3"
)

func openPostgres(conn io.ReadWriter, password string) ([]byte, error) {
	// pgconn.ConnectConfig requires ParseConfig, which reads environment
	// variables and local files. Only use the protocol codecs on this stream.
	startup := &pgproto3.StartupMessage{
		ProtocolVersion: pgproto3.ProtocolVersionNumber,
		Parameters:      map[string]string{"user": "app", "database": "app", "client_encoding": "UTF8"},
	}
	if sendPG(conn, startup) != nil || scram(conn, password) != nil {
		return nil, errHandshake
	}
	return postgresWelcome(conn)
}

func acceptPostgres(conn io.ReadWriter, password string) error {
	// libpq can try both encryption mechanisms before the real startup.
	var ssl, gss bool
	for {
		body, err := pgBody(conn, 10000) // PostgreSQL MAX_STARTUP_PACKET_LENGTH
		if err != nil {
			return errHandshake
		}
		if len(body) != 4 {
			var startup pgproto3.StartupMessage
			if startup.Decode(body) != nil {
				return errHandshake
			}
			params := startup.Parameters
			// Reject duplicate keys (the codec uses a map). A missing
			// database defaults to the username per PostgreSQL protocol.
			if _, empty := params[""]; empty || bytes.Count(body[4:], []byte{0}) != 2*len(params)+1 || params["user"] != "app" {
				return errHandshake
			}
			if db, ok := params["database"]; ok && db != "app" {
				return errHandshake
			}
			break
		}
		switch {
		case !ssl && (&pgproto3.SSLRequest{}).Decode(body) == nil:
			ssl = true
		case !gss && (&pgproto3.GSSEncRequest{}).Decode(body) == nil:
			gss = true
		default:
			return errHandshake
		}
		if write(conn, []byte{'N'}) != nil {
			return errHandshake
		}
	}

	// Only the ephemeral loopback password uses a cleartext challenge.
	if sendPG(conn, &pgproto3.AuthenticationCleartextPassword{}) != nil {
		return errHandshake
	}
	tag, data, err := pgMessage(conn, maxPassword+1)
	if err != nil || tag != 'p' || len(data) == 0 || data[len(data)-1] != 0 || !matches(data[:len(data)-1], password) {
		return errHandshake
	}
	return nil
}

// Read exact frames. pgproto3.Frontend and Backend buffer beyond a message,
// which would lose bytes when the caller switches to copying the raw stream.
func pgMessage(r io.Reader, limit uint32) (byte, []byte, error) {
	var tag [1]byte
	if _, err := io.ReadFull(r, tag[:]); err != nil {
		return 0, nil, errHandshake
	}
	data, err := pgBody(r, limit)
	return tag[0], data, err
}

func pgBody(r io.Reader, limit uint32) ([]byte, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, errHandshake
	}
	n := binary.BigEndian.Uint32(size[:])
	if n < 4 || n-4 > limit {
		return nil, errHandshake
	}
	body := make([]byte, n-4)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, errHandshake
	}
	return body, nil
}

func sendPG(w io.Writer, msg pgproto3.Message) error {
	buf, err := msg.Encode(nil)
	if err != nil {
		return errHandshake
	}
	return write(w, buf)
}

func readAuth(r io.Reader, msg pgproto3.AuthenticationResponseMessage) error {
	tag, data, err := pgMessage(r, 2048)
	if err != nil || tag != 'R' || msg.Decode(data) != nil {
		return errHandshake
	}
	// pgproto3 also accepts a list missing the final empty string.
	if _, offer := msg.(*pgproto3.AuthenticationSASL); offer && !bytes.HasSuffix(data, []byte{0, 0}) {
		return errHandshake
	}
	return nil
}

// Re-encode only known client settings. Never relay a BackendKeyData
// cancellation secret, notices, server errors, or arbitrary status strings.
func postgresWelcome(src io.Reader) ([]byte, error) {
	r := io.LimitReader(src, MaxWelcomeSize)
	var ok pgproto3.AuthenticationOk
	if readAuth(r, &ok) != nil {
		return nil, errHandshake
	}
	welcome, _ := ok.Encode(nil)
	for {
		tag, body, err := pgMessage(r, MaxWelcomeSize-5)
		if err != nil {
			return nil, errHandshake
		}
		switch tag {
		case 'S':
			var status pgproto3.ParameterStatus
			if status.Decode(body) != nil || len(status.Name)+len(status.Value)+2 != len(body) {
				return nil, errHandshake
			}
			if safeStatus(&status) {
				welcome, err = status.Encode(welcome)
				if err != nil {
					return nil, errHandshake
				}
			}
		case 'K':
			if len(body) != 8 {
				return nil, errHandshake
			}
		case 'N':
			// Drop notices, which may name internal resources.
		case 'Z':
			var ready pgproto3.ReadyForQuery
			if ready.Decode(body) != nil || ready.TxStatus != 'I' {
				return nil, errHandshake
			}
			return ready.Encode(welcome)
		default:
			return nil, errHandshake
		}
	}
}

var serverVersion = regexp.MustCompile(`^([0-9]{1,2}\.[0-9]{1,3})( |$)`)

func safeStatus(s *pgproto3.ParameterStatus) bool {
	switch s.Name {
	case "server_version":
		m := serverVersion.FindStringSubmatch(s.Value)
		if m == nil {
			return false
		}
		s.Value = m[1] // omit distribution/build details
		return true
	case "client_encoding", "server_encoding":
		return s.Value == "UTF8"
	case "integer_datetimes", "standard_conforming_strings", "in_hot_standby", "default_transaction_read_only", "is_superuser":
		return s.Value == "on" || s.Value == "off"
	case "session_authorization":
		return s.Value == "app"
	case "DateStyle":
		return s.Value == "ISO, MDY" || s.Value == "ISO, DMY" || s.Value == "ISO, YMD"
	case "IntervalStyle":
		return s.Value == "postgres"
	case "TimeZone":
		return s.Value == "UTC" || s.Value == "Etc/UTC" || s.Value == "GMT"
	}
	return false
}
