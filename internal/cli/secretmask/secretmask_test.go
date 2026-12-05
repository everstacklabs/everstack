package secretmask

import (
	"reflect"
	"testing"
)

func TestMasksMapsURLsAndStdioArgs(t *testing.T) {
	if got := StringMap(map[string]string{"Cookie": "session", "DATABASE_URL": "postgres://secret"}); !reflect.DeepEqual(got, map[string]string{"Cookie": Value, "DATABASE_URL": Value}) {
		t.Fatalf("map=%v", got)
	}
	if got := URL("https://user:pass@example.com/path?token=secret#fragment"); got != "https://example.com/path" {
		t.Fatalf("URL=%q", got)
	}
	want := []string{"--token=***", "--api-key", "***", "DATABASE_URL=***", "safe"}
	got := StdioArgs([]string{"--token=one", "--api-key", "two", "DATABASE_URL=postgres://secret", "safe"})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args=%v", got)
	}
}
