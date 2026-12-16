package dbwire

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/require"
)

func pg(t testing.TB, msgs ...pgproto3.Message) []byte {
	t.Helper()
	var b []byte
	for _, msg := range msgs {
		var err error
		b, err = msg.Encode(b)
		require.NoError(t, err)
	}
	return b
}

func startup(user, database string) *pgproto3.StartupMessage {
	return &pgproto3.StartupMessage{
		ProtocolVersion: pgproto3.ProtocolVersionNumber,
		Parameters:      map[string]string{"user": user, "database": database, "application_name": "test-client"},
	}
}

func TestPostgresLocalStartup(t *testing.T) {
	query := pg(t, &pgproto3.Query{String: "select 1"})
	client := stream(append(pg(t,
		&pgproto3.GSSEncRequest{}, &pgproto3.SSLRequest{}, startup("app", "app"),
		&pgproto3.PasswordMessage{Password: localPass},
	), query...))
	finish, err := Accept(t.Context(), "postgres", client, localPass)
	require.NoError(t, err)
	challenge := append([]byte("NN"), pg(t, &pgproto3.AuthenticationCleartextPassword{})...)
	require.Equal(t, challenge, client.out.Bytes())
	client.check(t)

	welcome := pg(t, &pgproto3.AuthenticationOk{},
		&pgproto3.ParameterStatus{Name: "server_version", Value: "16.16"},
		&pgproto3.ReadyForQuery{TxStatus: 'I'})
	require.NoError(t, finish(welcome, nil))
	require.Equal(t, append(challenge, welcome...), client.out.Bytes())
	require.Equal(t, query, client.in.Bytes())
	client.check(t)
}

func TestPostgresRejectsInvalidStartupAndPassword(t *testing.T) {
	auth := pg(t, &pgproto3.PasswordMessage{Password: localPass})
	start := pg(t, startup("app", "app"))
	duplicate := append([]byte{0, 0, 0, 0, 0, 3, 0, 0}, []byte("user\x00other\x00user\x00app\x00database\x00app\x00\x00")...)
	binary.BigEndian.PutUint32(duplicate, uint32(len(duplicate)))
	for _, input := range [][]byte{
		{0, 0, 0, 3}, {0xff, 0xff, 0xff, 0xff}, {0, 0, 0, 8, 0, 3, 0, 0},
		pg(t, &pgproto3.CancelRequest{}),
		pg(t, &pgproto3.SSLRequest{}, &pgproto3.SSLRequest{}),
		pg(t, &pgproto3.GSSEncRequest{}, &pgproto3.GSSEncRequest{}),
		append(duplicate, auth...),
		append(pg(t, startup("postgres", "app")), auth...),
		append(pg(t, startup("app", "other")), auth...),
		pg(t, startup("app", "app"), &pgproto3.Query{String: localPass}),
		pg(t, startup("app", "app"), &pgproto3.PasswordMessage{Password: "wrong"}),
		pg(t, startup("app", "app"), &pgproto3.PasswordMessage{Password: localPass + "\x00extra"}),
		append(bytes.Clone(start), 'p', 0xff, 0xff, 0xff, 0xff),
		append(bytes.Clone(start), auth[:len(auth)-1]...),
	} {
		c := stream(input)
		finish, err := Accept(t.Context(), "postgres", c, localPass)
		require.Nil(t, finish)
		require.Equal(t, errHandshake, err)
		require.NotContains(t, c.out.String(), localPass)
		c.check(t)
	}
}

func TestPostgresRejectsUntrustedWelcome(t *testing.T) {
	ok := &pgproto3.AuthenticationOk{}
	ready := &pgproto3.ReadyForQuery{TxStatus: 'I'}
	for _, data := range [][]byte{
		nil,
		pg(t, ready),
		pg(t, ok, &pgproto3.BackendKeyData{ProcessID: 88, SecretKey: 99}, ready),
		pg(t, ok, &pgproto3.ParameterStatus{Name: "application_name", Value: serverPass}, ready),
		pg(t, ok, &pgproto3.ParameterStatus{Name: "server_version", Value: "10.0.0.1"}, ready),
		pg(t, ok, &pgproto3.NoticeResponse{Message: "private.cluster.local"}, ready),
		pg(t, ok, &pgproto3.ReadyForQuery{TxStatus: 'T'}),
		pg(t, ok, ready, &pgproto3.AuthenticationCleartextPassword{}),
		pg(t, ok, &pgproto3.ErrorResponse{Message: serverPass}),
		append(pg(t, ok), 'K', 0, 0, 0, 4),
		append(pg(t, ok), 'S', 0, 0, 0, 5, 0),
		append(pg(t, ok), 'S', 0xff, 0xff, 0xff, 0xff),
		bytes.Repeat([]byte("X"), MaxWelcomeSize+1),
	} {
		c := stream(pg(t, startup("app", "app"), &pgproto3.PasswordMessage{Password: localPass}))
		finish, err := Accept(t.Context(), "postgres", c, localPass)
		require.NoError(t, err)
		require.Equal(t, errHandshake, finish(data, nil))
		require.Equal(t, pg(t, &pgproto3.AuthenticationCleartextPassword{}), c.out.Bytes())
	}
}

func TestPostgresRejectsMalformedSCRAMOffer(t *testing.T) {
	offer := pg(t, &pgproto3.AuthenticationSASL{AuthMechanisms: []string{"SCRAM-SHA-256"}})
	offer = offer[:len(offer)-1] // missing list terminator
	binary.BigEndian.PutUint32(offer[1:], uint32(len(offer)-1))
	upstream := stream(offer)
	welcome, err := Open(t.Context(), "postgres", upstream, serverPass)
	require.Nil(t, welcome)
	require.Equal(t, errHandshake, err)
	require.Equal(t, upstream.out.Len(), int(binary.BigEndian.Uint32(upstream.out.Bytes())))
}

func TestPostgresOpenRequiresSCRAM(t *testing.T) {
	for _, msg := range []pgproto3.Message{
		&pgproto3.AuthenticationCleartextPassword{},
		&pgproto3.AuthenticationMD5Password{},
		&pgproto3.AuthenticationOk{},
		&pgproto3.AuthenticationSASL{AuthMechanisms: []string{"PLAIN", "SCRAM-SHA-256-PLUS"}},
		&pgproto3.AuthenticationSASL{AuthMechanisms: []string{"", "SCRAM-SHA-256"}},
		&pgproto3.ErrorResponse{Message: "private.cluster.local " + serverPass},
	} {
		upstream := stream(pg(t, msg))
		welcome, err := Open(t.Context(), "postgres", upstream, serverPass)
		require.Nil(t, welcome)
		require.Equal(t, errHandshake, err)
		// Only the startup packet left the gateway. No password response.
		require.Equal(t, upstream.out.Len(), int(binary.BigEndian.Uint32(upstream.out.Bytes())))
		require.NotContains(t, upstream.out.String(), serverPass)
		upstream.check(t)
	}
}

func TestPostgresOpenSCRAMAndSanitizedWelcome(t *testing.T) {
	// In particular a pgconn.ParseConfig-based implementation must not
	// inherit alternate hosts, config files, credentials, or options.
	t.Setenv("PGSERVICE", "nonexistent-service")
	t.Setenv("PGHOST", "unexpected.invalid")
	t.Setenv("PGOPTIONS", "-c application_name=ambient")
	t.Setenv("PGPASSWORD", "ambient")
	for _, validSignature := range []bool{true, false} {
		upstream := stream(nil)
		extra := pg(t, &pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
		var response, verifier []byte
		stage := 0
		upstream.onWrite = func(data []byte) {
			stage++
			require.NotContains(t, string(data), serverPass)
			switch stage {
			case 1:
				var msg pgproto3.StartupMessage
				require.NoError(t, msg.Decode(data[4:]))
				require.Equal(t, map[string]string{"user": "app", "database": "app", "client_encoding": "UTF8"}, msg.Parameters)
				upstream.in.Write(pg(t, &pgproto3.AuthenticationSASL{AuthMechanisms: []string{"SCRAM-SHA-256"}}))
			case 2:
				var msg pgproto3.SASLInitialResponse
				require.Equal(t, byte('p'), data[0])
				require.NoError(t, msg.Decode(data[5:]))
				require.Equal(t, "SCRAM-SHA-256", msg.AuthMechanism)
				nonce, ok := strings.CutPrefix(string(msg.Data), "n,,n=,r=")
				require.True(t, ok)
				require.Len(t, nonce, 24)
				challenge := "r=" + nonce + "servernonce,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=16384"
				var err error
				response, verifier, err = proof(serverPass, nonce, challenge)
				require.NoError(t, err)
				upstream.in.Write(pg(t, &pgproto3.AuthenticationSASLContinue{Data: []byte(challenge)}))
			case 3:
				require.Equal(t, pg(t, &pgproto3.SASLResponse{Data: response}), data)
				if !validSignature {
					verifier[2] ^= 1
				}
				upstream.in.Write(pg(t,
					&pgproto3.AuthenticationSASLFinal{Data: verifier},
					&pgproto3.AuthenticationOk{},
					&pgproto3.ParameterStatus{Name: "server_version", Value: "16.16 (private.cluster.local)"},
					&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"},
					&pgproto3.ParameterStatus{Name: "TimeZone", Value: "10.0.0.1"},
					&pgproto3.ParameterStatus{Name: "application_name", Value: serverPass},
					&pgproto3.NoticeResponse{Message: "private.cluster.local " + serverPass},
					&pgproto3.BackendKeyData{ProcessID: 55, SecretKey: 12345678},
					&pgproto3.ReadyForQuery{TxStatus: 'I'},
				))
				upstream.in.Write(extra)
			default:
				t.Fatal("unexpected upstream write")
			}
		}
		welcome, err := Open(t.Context(), "postgres", upstream, serverPass)
		require.Equal(t, 3, stage)
		upstream.check(t)
		if !validSignature {
			require.Equal(t, errHandshake, err)
			require.Nil(t, welcome)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, pg(t,
			&pgproto3.AuthenticationOk{},
			&pgproto3.ParameterStatus{Name: "server_version", Value: "16.16"},
			&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"},
			&pgproto3.ReadyForQuery{TxStatus: 'I'},
		), welcome)
		require.Equal(t, extra, upstream.in.Bytes())
	}
}

func TestPostgresWelcomeBudget(t *testing.T) {
	frame := pg(t, &pgproto3.ParameterStatus{Name: "integer_datetimes", Value: "on"})
	payload := append(pg(t, &pgproto3.AuthenticationOk{}), bytes.Repeat(frame, MaxWelcomeSize/len(frame)+1)...)
	payload = append(payload, pg(t, &pgproto3.ReadyForQuery{TxStatus: 'I'})...)
	r := bytes.NewReader(payload)
	welcome, err := postgresWelcome(r)
	require.Nil(t, welcome)
	require.Equal(t, errHandshake, err)
	require.LessOrEqual(t, len(payload)-r.Len(), MaxWelcomeSize)
}

func TestSCRAMProof(t *testing.T) {
	// RFC 7677 example with PostgreSQL's empty SCRAM username. Expected
	// values computed independently using Python hashlib.pbkdf2_hmac.
	const nonce = "rOprNGfwEbeRWgbNEkqO"
	const r = "r=" + nonce + "%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0"
	response, verifier, err := proof("pencil", nonce, r+",s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096")
	require.NoError(t, err)
	require.Equal(t, "c=biws,"+r+",p=qvT2SWdEH5Q06albL+hjSYuUhCG7VndFyzIb7CK4n9k=", string(response))
	require.Equal(t, "v=3HO6Qt1M4MKJrmlKaoOqLAI0/0TV0HZe7J9H3MBtSOg=", string(verifier))

	for _, invalid := range []string{
		"", "r=wrong,s=c2FsdA==,i=4096", "r=" + nonce + ",s=c2FsdA==,i=4096",
		r + ",s=,i=4096", r + ",s=!,i=4096", r + ",s=c2FsdA==,i=0",
		r + ",s=c2FsdA==,i=1000000000", r + ",s=c2FsdA==,i=4096,extra",
		r + "\r\n,s=c2FsdA==,i=4096", r + ",s=c2FsdA==,i=+4096",
	} {
		_, _, err := proof("pencil", nonce, invalid)
		require.Equal(t, errHandshake, err)
	}
}

func FuzzClientHandshake(f *testing.F) {
	f.Add(pg(f, startup("app", "app"), &pgproto3.PasswordMessage{Password: localPass}))
	f.Add(pg(f, &pgproto3.SSLRequest{}, &pgproto3.GSSEncRequest{}))
	f.Add(redisCommand("AUTH", "app", localPass))
	f.Add(redisCommand("HELLO", "3", "AUTH", "app", localPass, "SETNAME", "client"))
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxWelcomeSize {
			t.Skip()
		}
		for _, kind := range []string{"postgres", "redis"} {
			client := stream(data)
			finish, err := Accept(t.Context(), kind, client, localPass)
			if err != nil {
				require.Nil(t, finish)
				require.Equal(t, errHandshake, err)
				continue
			}
			require.Contains(t, string(data[:len(data)-client.in.Len()]), localPass)
			require.NotContains(t, client.out.String(), localPass)
		}
	})
}
