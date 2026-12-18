package fcagent

import (
	"context"
	"testing"
)

func TestBearerToken_SendsAuthorizationMetadata(t *testing.T) {
	creds := bearerToken("abc123")
	md, err := creds.GetRequestMetadata(context.Background(), "/everstack.firecracker.v1.FirecrackerAgent/NodeInfo")
	if err != nil {
		t.Fatalf("GetRequestMetadata: %v", err)
	}
	if got := md["authorization"]; got != "Bearer abc123" {
		t.Fatalf("authorization = %q, want %q", got, "Bearer abc123")
	}
	// The gateway dials agents over plain gRPC inside the cluster today;
	// the token must still be attached on an insecure transport.
	if creds.RequireTransportSecurity() {
		t.Fatal("bearer token must not require transport security")
	}
}

func TestResolveAuthToken_ConfigWinsOverEnv(t *testing.T) {
	t.Setenv(authTokenEnv, "from-env")
	if got := resolveAuthToken("from-config"); got != "from-config" {
		t.Fatalf("got %q, want config value", got)
	}
}

func TestResolveAuthToken_FallsBackToEnvAndTrims(t *testing.T) {
	t.Setenv(authTokenEnv, "  from-env \n")
	if got := resolveAuthToken(""); got != "from-env" {
		t.Fatalf("got %q, want trimmed env value", got)
	}
}

func TestResolveAuthToken_EmptyWhenUnset(t *testing.T) {
	t.Setenv(authTokenEnv, "")
	if got := resolveAuthToken(" "); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestResolveRunnerTLS(t *testing.T) {
	const prefix = "EVS_SANDBOX_FIRECRACKER_AGENT_TLS_"
	for _, key := range []string{"CLIENT_CERT", "CLIENT_KEY", "SERVER_CA", "SERVER_NAME"} {
		t.Setenv(prefix+key, "")
	}
	cfg := TLSConfig{ClientCert: "config.crt", ClientKey: "config.key", ServerCA: "ca.crt", ServerName: "service"}
	if got := resolveTLS(cfg); got != cfg {
		t.Fatal("overrode configured TLS without environment variables")
	}
	t.Setenv(prefix+"CLIENT_CERT", "  client.crt ")
	t.Setenv(prefix+"CLIENT_KEY", "client.key")
	t.Setenv(prefix+"SERVER_CA", "root.crt")
	t.Setenv(prefix+"SERVER_NAME", "runner.test")
	if got := resolveTLS(cfg); got != (TLSConfig{ClientCert: "client.crt", ClientKey: "client.key", ServerCA: "root.crt", ServerName: "runner.test"}) {
		t.Fatal("did not apply the runner TLS environment")
	}
	// Deliberately incomplete credentials must fail before discovery in
	// both the VM backend and the isolated-functions client.
	t.Setenv(prefix+"CLIENT_KEY", "")
	c := Config{Service: "127.0.0.1:1"}
	if _, err := New(c); err == nil {
		t.Error("sandbox backend accepted partial TLS")
	}
	if _, _, err := NewClientPool(c); err == nil {
		t.Error("functions backend accepted partial TLS")
	}
}

func TestBuildDialOptions_AttachesBearerWhenTokenSet(t *testing.T) {
	with, err := buildDialOptions(TLSConfig{}, "tok")
	if err != nil {
		t.Fatalf("buildDialOptions: %v", err)
	}
	without, err := buildDialOptions(TLSConfig{}, "")
	if err != nil {
		t.Fatalf("buildDialOptions: %v", err)
	}
	if len(with) != len(without)+1 {
		t.Fatalf("expected exactly one extra dial option for the bearer token, got %d vs %d", len(with), len(without))
	}
}
