package apikey

import (
	"testing"
	"time"
)

func TestCacheUntilNeverOutlivesTheKey(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	if got := CacheUntil(now, 5*time.Minute, nil); !got.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("no expiry: got %v", got)
	}
	soon := now.Add(30 * time.Second)
	if got := CacheUntil(now, 5*time.Minute, &soon); !got.Equal(soon) {
		t.Fatalf("expiring key cached past its expiry: %v", got)
	}
	later := now.Add(time.Hour)
	if got := CacheUntil(now, 5*time.Minute, &later); !got.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("distant expiry: got %v", got)
	}
}

func TestValidateExpiry(t *testing.T) {
	now := time.Now()
	for name, at := range map[string]time.Time{"past": now.Add(-time.Hour), "now": now, "under a minute": now.Add(30 * time.Second)} {
		if err := ValidateExpiry(&at, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := now.Add(2 * time.Minute)
	if err := ValidateExpiry(&ok, now); err != nil {
		t.Errorf("future expiry refused: %v", err)
	}
	if err := ValidateExpiry(nil, now); err != nil {
		t.Errorf("no expiry refused: %v", err)
	}
}
