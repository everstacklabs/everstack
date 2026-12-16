package engine

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRunPrivacySeparatesAuthorCredentialsFromHistory(t *testing.T) {
	metadata := map[string]string{
		"AuthorIZation": "Bearer fixture-private",
		"Cookie":        "id=fixture-cookie", "X-API-Key": "fixture-credential",
		"X-Evs-Api-Key": "another-value", "X-Billing": "custom-value", "client_secret": "customer-value",
		"locale": "fr", "session_id": "s1", "user_id": "user", "note": "a copy of fixture-private",
	}
	graph := &Graph{Nodes: map[string]*GraphNode{"auth": {Type: "auth", Config: map[string]any{"headerName": "x-billing"}}}}
	p := NewRunPrivacy(graph, metadata)
	if got := p.Metadata(metadata); !reflect.DeepEqual(got, map[string]string{"locale": "fr", "session_id": "s1", "user_id": "user"}) {
		t.Fatalf("unexpected metadata keys (%d)", len(got))
	}
	if metadata["AuthorIZation"] != "Bearer fixture-private" || metadata["X-Billing"] != "custom-value" {
		t.Fatal("changed live credentials")
	}
	data := []byte(`[{"data":{"Authorization":"secret-1","X-Billing":"secret-2","text":"use fixture-private","claims":{"subject":"secret-3"},"user":9007199254740993,"completion_tokens":12,"items":[{"api_key":"secret-4","key":"safe"}]}}]`)
	safe := string(p.JSON(data))
	for _, bad := range []string{"secret-", "fixture-private"} {
		if strings.Contains(safe, bad) {
			t.Fatal("sensitive values left in stored outputs")
		}
	}
	if !json.Valid([]byte(safe)) || !strings.Contains(safe, "9007199254740993") || !strings.Contains(safe, `"completion_tokens":12`) || !strings.Contains(safe, `"key":"safe"`) {
		t.Fatal("damaged ordinary fields")
	}
	logData := p.LogData(map[string]string{"output_json": "sensitive", "output_preview": "sensitive", "audio": "sensitive", "token": "sensitive", "model": "studio", "error": "failure custom-value"})
	if !reflect.DeepEqual(logData, map[string]string{"model": "studio", "error": "failure [redacted]"}) {
		t.Fatal("invalid operational log fields")
	}
}

func TestMetadataCredentialsOnToolsAndWebhooks(t *testing.T) {
	settings := map[string]any{"authentication": map[string]any{"type": "basic", "metadataKey": "partner"}}
	graph := &Graph{Nodes: map[string]*GraphNode{
		"tool":   {Type: "agentTool", Config: map[string]any{"kind": "httpRequest", "settings": settings}},
		"notify": {Type: "webhook", Config: map[string]any{"authentication": map[string]any{"type": "header", "metadataKey": "workspace", "header": "X-Delivery"}}},
	}}
	metadata := map[string]string{"partner": "user:secret-value", "workspace": "delivery-access", "region": "west"}
	mask := NewRunPrivacy(graph, metadata)
	if !reflect.DeepEqual(mask.Metadata(metadata), map[string]string{"region": "west"}) {
		t.Fatal("credential retained in metadata")
	}
	for _, v := range []string{"secret-value", "user:secret-value", base64.StdEncoding.EncodeToString([]byte(metadata["partner"])), "delivery-access"} {
		if strings.Contains(mask.Text("response "+v), v) {
			t.Error("credential retained in operational fields")
		}
	}
}
