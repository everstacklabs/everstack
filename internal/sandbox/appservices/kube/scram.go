package kube

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
)

// Four times the RFC 7677 minimum for the controller's random 256-bit
// passwords. Clients pay this cost on each new PostgreSQL connection.
const scramIterations = 16384

// Cache only derived values. A different resource or password must miss
// even when a caller reuses the same driver and Kubernetes object name.
type verifierKey struct {
	salt         [16]byte
	passwordHash [sha256.Size]byte
}

func (d *Driver) postgresVerifier(r appservices.Resource) (string, error) {
	// The controller randomly generates the UUID once. Deriving the salt
	// from that identity keeps it stable across retries, PVC binding and
	// gateway restarts without trusting any input from the live Secret.
	sum := sha256.Sum256([]byte("everstack/postgres/scram/v1\x00" + r.ID + "\x00" + r.Tenant))
	key := verifierKey{salt: [16]byte(sum[:16]), passwordHash: sha256.Sum256([]byte(r.Password))}
	if verifier, ok := d.verifiers.Get(key); ok {
		return verifier, nil
	}

	// RFC 5802: the validated lower-case hex password is already SASLprep
	// invariant. PostgreSQL stores StoredKey and ServerKey, never ClientKey.
	salted, err := pbkdf2.Key(sha256.New, r.Password, key.salt[:], scramIterations, sha256.Size)
	if err != nil {
		return "", errors.New("app services: cannot derive PostgreSQL verifier")
	}
	derive := func(label string) []byte {
		mac := hmac.New(sha256.New, salted)
		mac.Write([]byte(label))
		return mac.Sum(nil)
	}
	storedKey := sha256.Sum256(derive("Client Key"))
	serverKey := derive("Server Key")
	encode := base64.StdEncoding.EncodeToString
	verifier := fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", scramIterations,
		encode(key.salt[:]), encode(storedKey[:]), encode(serverKey))
	d.verifiers.Add(key, verifier)
	return verifier, nil
}
