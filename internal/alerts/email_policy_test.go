package alerts

import (
	"context"
	"testing"
	"time"
)

func TestTestEmailLimiter(t *testing.T) {
	l := &testEmailLimiter{sends: map[string][]time.Time{}}
	now := time.Now()
	for i := 0; i < testEmailsPerDay; i++ {
		if err := l.allow("t1", now); err != nil {
			t.Fatalf("send %d refused: %v", i, err)
		}
	}
	if err := l.allow("t1", now); err != ErrTestEmailLimit {
		t.Fatalf("want limit, got %v", err)
	}
	if err := l.allow("t2", now); err != nil {
		t.Fatalf("other tenant refused: %v", err)
	}
	if err := l.allow("t1", now.Add(25*time.Hour)); err != nil {
		t.Fatalf("next day refused: %v", err)
	}
}

func TestCheckEmailRecipientsHardCap(t *testing.T) {
	addrs := make([]string, maxEmailRecipients+1)
	for i := range addrs {
		addrs[i] = "a@example.com"
	}
	if err := CheckEmailRecipients(context.Background(), "t", addrs); err != ErrTooManyRecipients {
		t.Fatalf("want ErrTooManyRecipients, got %v", err)
	}
}

func TestWithoutEmail(t *testing.T) {
	if emailSkipped(context.Background()) {
		t.Fatal("plain context skips email")
	}
	if !emailSkipped(WithoutEmail(context.Background())) {
		t.Fatal("WithoutEmail did not skip email")
	}
}
