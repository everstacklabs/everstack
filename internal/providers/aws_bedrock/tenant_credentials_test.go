package aws_bedrock

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

func TestTenantCredentialWinsOverSDKEnvironment(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "host-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "host-secret")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "host-bearer")
	var requests []func()
	for _, tc := range []struct{ credential, auth, session string }{
		{"tenant-token", "Bearer tenant-token", ""},
		{`{"access_key_id":"tenant-id","secret_access_key":"tenant-secret","session_token":"tenant-session"}`, "Credential=tenant-id/", "tenant-session"},
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.Header.Get("Authorization"), tc.auth) || r.Header.Get("X-Amz-Security-Token") != tc.session {
				t.Error("request did not authenticate as the configured tenant")
			}
			fmt.Fprint(w, `{"output":{"message":{"role":"assistant","content":[{"text":"ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`)
		}))
		t.Cleanup(srv.Close)
		p, err := NewProvider(Config{Region: "us-east-1", BaseURL: srv.URL, Credential: tc.credential})
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, func() {
			_, err := p.client.Converse(context.Background(), &bedrockruntime.ConverseInput{ModelId: aws.String("model")}, func(o *bedrockruntime.Options) { o.HTTPClient = srv.Client() })
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	// Both clients are resident before either signs a request.
	for _, request := range requests {
		request()
	}
	requests[0]()
}

func TestTenantFactoryBindsSelectedKey(t *testing.T) {
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "host-token")
	build, _ := factory.Default.Get("aws-bedrock")
	for _, in := range []factory.AggregatedInput{
		{TenantOwned: true},
		{TenantOwned: true, APIKey: `{"access_key_id":"missing-secret"}`},
		{TenantOwned: true, APIKey: "legacy", APIKeys: []factory.APIKeyInput{{ID: "disabled", IsActive: false, KeyEncrypted: "disabled"}}},
		{TenantOwned: true, APIKey: "legacy", APIKeys: []factory.APIKeyInput{{ID: "missing", IsActive: true}}},
	} {
		if _, err := build(in); err == nil {
			t.Fatal("provider accepted missing or unusable tenant credentials")
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=active-id/") {
			t.Error("wrong selected key")
		}
		fmt.Fprint(w, `{"output":{"message":{"role":"assistant","content":[{"text":"ok"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`)
	}))
	defer srv.Close()
	p, err := build(factory.AggregatedInput{BaseURL: srv.URL, TenantOwned: true, APIKeys: []factory.APIKeyInput{
		{ID: "off", IsActive: false, KeyEncrypted: "off"},
		{ID: "served", IsActive: true, Source: "manual", KeyEncrypted: `{"access_key_id":"active-id","secret_access_key":"secret"}`},
	}})
	if err != nil {
		t.Fatal(err)
	}
	served, ok := gw.UnwrapTo[interface{ ServedKeyID() string }](p)
	if !ok || served.ServedKeyID() != "served" {
		t.Fatal("rotation and billing must identify the selected key")
	}
	got, err := p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "test.model", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hello"))}})
	if err != nil || got.KeySource != "manual" {
		t.Fatalf("key source=%q err=%v", got.KeySource, err)
	}
}

func TestExpiredSessionAllowsTenantKeyRotation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-amzn-errortype", "ExpiredTokenException")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"message":"expired"}`)
	}))
	defer srv.Close()
	p, err := NewProvider(Config{Region: "us-east-1", BaseURL: srv.URL, Credential: `{"access_key_id":"session","secret_access_key":"secret","session_token":"expired"}`})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Chat(context.Background(), gw.ChatCompletionRequest{Model: "test.model", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hello"))}})
	up, ok := gw.AsUpstreamError(err)
	if !ok || up.StatusCode != 400 || !retrypolicy.IsAuthenticationError(err) {
		t.Fatalf("expired key did not request rotation, err=%v", err)
	}
}

type stsFixture func(*http.Request) (*http.Response, error)

func (f stsFixture) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestAssumedRoleRefreshIsIsolatedByTenant(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "host-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "host-secret")
	const role = "arn:aws:iam::123456789012:role/bedrock"
	calls := map[string]int{}
	stsHTTP := stsFixture(func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		tenant := r.Form.Get("ExternalId")
		if r.Form.Get("RoleArn") != role || !strings.Contains(r.Header.Get("Authorization"), "Credential=source-"+tenant+"/") {
			return nil, fmt.Errorf("STS did not use the tenant's source identity and role")
		}
		calls[tenant]++
		expires := time.Now().Add(time.Hour)
		if tenant == "a" && calls[tenant] == 1 {
			expires = time.Now().Add(10 * time.Second)
		}
		xml := fmt.Sprintf(`<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult><Credentials><AccessKeyId>assumed-%s-%d</AccessKeyId><SecretAccessKey>secret</SecretAccessKey><SessionToken>token</SessionToken><Expiration>%s</Expiration></Credentials></AssumeRoleResult></AssumeRoleResponse>`, tenant, calls[tenant], expires.UTC().Format(time.RFC3339))
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(xml))}, nil
	})
	identity := func(tenant string) aws.CredentialsProvider {
		t.Helper()
		raw := fmt.Sprintf(`{"access_key_id":"source-%s","secret_access_key":"secret","role_arn":%q,"external_id":%q}`, tenant, role, tenant)
		apply, err := credentialOptions(raw, aws.Config{Region: "us-east-1", HTTPClient: stsHTTP})
		if err != nil {
			t.Fatal(err)
		}
		var o bedrockruntime.Options
		apply(&o)
		return o.Credentials
	}
	a, b := identity("a"), identity("b")
	for _, step := range []struct {
		provider aws.CredentialsProvider
		want     string
	}{
		{a, "assumed-a-1"}, {b, "assumed-b-1"}, {a, "assumed-a-2"}, {b, "assumed-b-1"}, {a, "assumed-a-2"},
	} {
		got, err := step.provider.Retrieve(context.Background())
		if err != nil || got.AccessKeyID != step.want {
			t.Fatalf("tenant session = %q, want %q, err=%v", got.AccessKeyID, step.want, err)
		}
	}
	if calls["a"] != 2 || calls["b"] != 1 {
		t.Fatalf("STS calls = %v", calls)
	}
}
