package alerts

import (
	"context"
	"testing"
)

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
