package dbwire

import (
	"fmt"
	"io"
	"strings"
)

const redisOK = "+OK\r\n"

// A fresh connection starts in DB 0. AUTH does not change it.
func openRedis(conn io.ReadWriter, password string) ([]byte, error) {
	if write(conn, redisCommand("AUTH", "app", password)) != nil {
		return nil, errHandshake
	}
	var response [len(redisOK)]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil || string(response[:]) != redisOK {
		return nil, errHandshake
	}
	return []byte(redisOK), nil
}

func redisCommand(args ...string) []byte {
	data := fmt.Appendf(nil, "*%d\r\n", len(args))
	for _, arg := range args {
		data = fmt.Appendf(data, "$%d\r\n%s\r\n", len(arg), arg)
	}
	return data
}

// Accept only RESP arrays of bulk strings, with an explicit ACL username.
// Read exact lengths so AUTH and the first command can share a TCP packet.
func acceptRedis(r io.Reader, password string) ([]byte, error) {
	n, err := redisLength(r, '*', 7)
	if err != nil || (n != 3 && n != 5 && n != 7) {
		return nil, errHandshake
	}
	args := make([]string, n)
	for i := range args {
		size, err := redisLength(r, '$', maxPassword)
		if err != nil {
			return nil, errHandshake
		}
		data := make([]byte, size+2)
		if _, err = io.ReadFull(r, data); err != nil || string(data[size:]) != "\r\n" {
			return nil, errHandshake
		}
		args[i] = string(data[:size])
	}

	var hello []byte
	if n != 3 {
		if !strings.EqualFold(args[0], "HELLO") || (args[1] != "2" && args[1] != "3") {
			return nil, errHandshake
		}
		// Rebuild from the protocol number alone. Neither AUTH nor any
		// local client metadata (optional SETNAME) belongs in the tunnel.
		hello = redisCommand("HELLO", args[1])
		args = args[2:]
		if n == 7 {
			switch {
			case strings.EqualFold(args[0], "SETNAME"):
				args = args[2:]
			case strings.EqualFold(args[3], "SETNAME"):
				args = args[:3]
			default:
				return nil, errHandshake
			}
		}
	}
	if !strings.EqualFold(args[0], "AUTH") || args[1] != "app" || !matches([]byte(args[2]), password) {
		return nil, errHandshake
	}
	return hello, nil
}

func redisLength(r io.Reader, prefix byte, limit int) (int, error) {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != prefix {
		return 0, errHandshake
	}
	n := 0
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, errHandshake
		}
		if b[0] == '\r' && n > 0 {
			if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != '\n' {
				return 0, errHandshake
			}
			return n, nil
		}
		if b[0] < '0' || b[0] > '9' {
			return 0, errHandshake
		}
		n = n*10 + int(b[0]-'0')
		if n == 0 || n > limit {
			return 0, errHandshake
		}
	}
}
