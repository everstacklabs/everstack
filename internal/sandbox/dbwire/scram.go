package dbwire

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgproto3"
)

// pgconn's SCRAM client is private. Implement just the RFC 5802 / 7677
// exchange needed by the managed service. Never fall back to MD5, cleartext,
// or trust authentication, and require proof from the server too.
func scram(conn io.ReadWriter, password string) error {
	const mechanism = "SCRAM-SHA-256"
	var offer pgproto3.AuthenticationSASL
	if readAuth(conn, &offer) != nil || !slices.Contains(offer.AuthMechanisms, mechanism) || slices.Contains(offer.AuthMechanisms, "") {
		return errHandshake
	}
	var random [18]byte
	rand.Read(random[:])
	nonce := base64.StdEncoding.EncodeToString(random[:])
	first := "n=,r=" + nonce
	if sendPG(conn, &pgproto3.SASLInitialResponse{AuthMechanism: mechanism, Data: []byte("n,," + first)}) != nil {
		return errHandshake
	}
	var challenge pgproto3.AuthenticationSASLContinue
	if readAuth(conn, &challenge) != nil {
		return errHandshake
	}
	response, verifier, err := proof(password, nonce, string(challenge.Data))
	if err != nil || sendPG(conn, &pgproto3.SASLResponse{Data: response}) != nil {
		return errHandshake
	}
	var final pgproto3.AuthenticationSASLFinal
	if readAuth(conn, &final) != nil || !hmac.Equal(final.Data, verifier) {
		return errHandshake
	}
	return nil
}

func proof(password, nonce, challenge string) (response, verifier []byte, err error) {
	// The managed verifier uses a hex password (SASLprep invariant), a
	// 16-byte salt and 16384 rounds. Bound even an invalid server's CPU cost.
	for _, c := range challenge {
		if c < '!' || c > '~' {
			return nil, nil, errHandshake
		}
	}
	r, rest, ok := strings.Cut(challenge, ",s=")
	if !ok || !strings.HasPrefix(r, "r="+nonce) || len(r) <= len(nonce)+2 || len(r) > 256 || strings.Contains(r, ",") {
		return nil, nil, errHandshake
	}
	s, i, ok := strings.Cut(rest, ",i=")
	if !ok || len(s) > 128 {
		return nil, nil, errHandshake
	}
	salt, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(salt) == 0 {
		return nil, nil, errHandshake
	}
	rounds, err := strconv.Atoi(i)
	if err != nil || strconv.Itoa(rounds) != i || rounds < 4096 || rounds > 100000 {
		return nil, nil, errHandshake
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return nil, nil, errHandshake
	}
	withoutProof := "c=biws," + r
	auth := "n=,r=" + nonce + "," + challenge + "," + withoutProof
	mac := func(key []byte, text string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	clientKey := mac(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	signature := mac(storedKey[:], auth)
	for i := range signature {
		signature[i] ^= clientKey[i]
	}
	encode := base64.StdEncoding.EncodeToString
	serverKey := mac(salted, "Server Key")
	return []byte(withoutProof + ",p=" + encode(signature)), []byte("v=" + encode(mac(serverKey, auth))), nil
}
