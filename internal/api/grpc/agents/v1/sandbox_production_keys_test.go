package v1

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"testing"

	sshstore "github.com/everstacklabs/everstack/internal/ssh"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestProductionSSHKeyOwnership(t *testing.T) {
	s, tenant, _ := productionRPCFixture(t)
	db := s.sandboxApps.Projects.DB
	s.SetSSHKeyStore(sshstore.NewKeyStore(db))
	gateway := machineTransports(t, s).gateway
	call := func(t *testing.T, ctx context.Context, verb, path string, data []byte, want int) []byte {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, verb, "/v1/settings/ssh-keys"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		gateway.ServeHTTP(w, r)
		require.Equal(t, want, w.Code)
		return w.Body.Bytes()
	}
	for _, actor := range machineCallers {
		if actor.role == "viewer" || actor.name == "no-decision" {
			continue
		}
		t.Run(actor.name, func(t *testing.T) {
			ctx := actor.context(t.Context(), tenant)
			pub, _, err := ed25519.GenerateKey(rand.Reader)
			require.NoError(t, err)
			key, err := ssh.NewPublicKey(pub)
			require.NoError(t, err)
			body, err := protojson.Marshal(&pb.AddSSHKeyRequest{Name: actor.name, PublicKey: string(ssh.MarshalAuthorizedKey(key))})
			require.NoError(t, err)
			resp := &pb.AddSSHKeyResponse{}
			require.NoError(t, protojson.Unmarshal(call(t, ctx, "POST", "", body, 200), resp))
			call(t, ctx, "DELETE", fmt.Sprintf("/%d", resp.GetKey().GetId()), nil, 200)
		})
	}
	call(t, machineCallers[2].context(t.Context(), tenant), "DELETE", "/1", nil, 403)
	call(t, machineCallers[0].context(t.Context(), tenant), "DELETE", "/1", nil, 200)
}
