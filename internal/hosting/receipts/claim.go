package receipts

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/services/encryption"
)

const (
	macVersion = 1
	maxTTL     = 30 * 24 * time.Hour
)

var (
	operationName = regexp.MustCompile(`^[a-z][a-z0-9_]*([.][a-z][a-z0-9_]*)+$`)
	resultKey     = regexp.MustCompile(`^(id|[a-z][a-z0-9_]{0,28}_id)$`)
	resultID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,254}$`)
)

func validID(id string) bool {
	return id != "" && len(id) <= 255 && utf8.ValidString(id) && strings.TrimSpace(id) == id &&
		strings.IndexFunc(id, unicode.IsControl) < 0
}

func (c Claim) lifetime() time.Duration {
	if c.TTL != 0 {
		return c.TTL
	}
	if c.Operation == "hosting.app_start" {
		return maxTTL
	}
	return 7 * 24 * time.Hour
}

func (s *Store) input(k Key, c Claim) ([]byte, error) {
	if !k.valid() || !validID(c.Actor) || !validID(c.Membership) ||
		len(c.Operation) > 64 || !operationName.MatchString(c.Operation) ||
		(c.Project != "" && !validID(c.Project)) ||
		(c.Environment != "" && (c.Project == "" || !validID(c.Environment))) ||
		(c.Component != "" && (c.Environment == "" || !validID(c.Component))) ||
		c.lifetime() < time.Microsecond || c.lifetime() > maxTTL {
		return nil, ErrInvalid
	}
	if !s.Cipher.HasKeyring() {
		return nil, ErrUnavailable
	}
	raw, err := json.Marshal(c.Input)
	if err != nil || len(raw) > 1<<20 {
		return nil, ErrInvalid
	}
	// Normalize object ordering across typed requests, preserving large IDs.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if dec.Decode(&value) != nil || value == nil {
		return nil, ErrInvalid
	}
	return json.Marshal(value)
}

func resultIDs(raw []byte) ([]byte, error) {
	var ids map[string]string
	if len(raw) > 4096 || json.Unmarshal(raw, &ids) != nil || len(ids) == 0 {
		return nil, ErrInvalid
	}
	for k, v := range ids {
		if !resultKey.MatchString(k) || !resultID.MatchString(v) {
			return nil, ErrInvalid
		}
	}
	result, err := json.Marshal(ids)
	// jsonb::text adds a space after each colon and comma.
	if err != nil || len(result)+2*len(ids)-1 > 4096 {
		return nil, ErrInvalid
	}
	return result, nil
}

// Authenticate the full intent so changed secret edits also conflict. A
// random key per request prevents offline guesses and cross-request matches.
func inputMAC(key []byte, k Key, c Claim, input []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("evs-receipt-v1\x00" + k.Tenant + "\x00" + c.Operation + "\x00"))
	h.Write(input)
	return h.Sum(nil)
}

// The credential envelope binds this key to its tenant and immutable result.
// Its authenticated key ID chooses the appropriate key during rotation.
func reference(k Key, c Claim, result, mac []byte) string {
	return encryption.Reference("hosting.operations.input.v1", strings.ToLower(k.RequestID), c.Actor,
		c.Membership, c.Operation, c.Project, c.Environment, c.Component, string(result), hex.EncodeToString(mac))
}

func (s *Store) seal(k Key, c Claim, input, result []byte) ([]byte, string, error) {
	key := make([]byte, sha256.Size)
	rand.Read(key)
	mac := inputMAC(key, k, c, input)
	sealed, err := s.Cipher.EncryptNewFor(k.Tenant, reference(k, c, result, mac), hex.EncodeToString(key))
	if err != nil {
		return nil, "", ErrUnavailable
	}
	return mac, sealed, nil
}

func (s *Store) verify(k Key, c Claim, input, result, mac []byte, sealed string) error {
	plain, err := s.Cipher.DecryptFor(k.Tenant, reference(k, c, result, mac), sealed)
	if err != nil {
		return ErrUnavailable
	}
	key, err := hex.DecodeString(plain)
	if err != nil || len(key) != sha256.Size {
		return ErrUnavailable
	}
	if !hmac.Equal(inputMAC(key, k, c, input), mac) {
		return ErrConflict
	}
	return nil
}
