package recentset

import "testing"

func TestSetEvictsOldestID(t *testing.T) {
	set := New(2)
	if !set.Add("a") || !set.Add("b") || set.Add("a") {
		t.Fatal("initial deduplication failed")
	}
	if !set.Add("c") || !set.Add("a") {
		t.Fatal("oldest ID was not evicted")
	}
}
