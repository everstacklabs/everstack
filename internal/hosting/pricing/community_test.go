//go:build !enterprise && !dev && !internal

package pricing

import (
	"context"
	"testing"
	"time"
)

func TestCommunityHasNoHostedPrices(t *testing.T) {
	cache := NewCache(nil)
	if err := cache.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if cache.ForMonth(at) != nil || cache.Pinned(at, Pin{Version: 1}) != nil {
		t.Fatal("community must not expose hosted prices")
	}
	var book *Book
	if book.Project(nil) != nil || book.Value(Measurement{}) != nil {
		t.Fatal("an unavailable estimate must not be reported as a price")
	}
}
