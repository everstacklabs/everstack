package firecracker

import (
	"errors"
	"sync"
	"testing"
)

// resetSubnetAllocator wipes the global allocator between tests so
// state from one case can't leak into another. Lives only in test
// code because production never wants to reset mid-run.
func resetSubnetAllocator() {
	subnetAllocMu.Lock()
	subnetInUse = map[int]struct{}{}
	subnetCursor = 0
	subnetAllocMu.Unlock()
}

func TestAllocateSubnet_ReleaseRoundtrip(t *testing.T) {
	resetSubnetAllocator()

	first, err := AllocateSubnet()
	if err != nil {
		t.Fatalf("first allocate: %v", err)
	}
	second, err := AllocateSubnet()
	if err != nil {
		t.Fatalf("second allocate: %v", err)
	}
	if first == second {
		t.Fatalf("allocator returned duplicate subnet %d", first)
	}

	ReleaseSubnet(first)
	third, err := AllocateSubnet()
	if err != nil {
		t.Fatalf("third allocate: %v", err)
	}
	if third == second {
		t.Fatalf("post-release allocation %d collides with still-held %d", third, second)
	}
}

func TestAllocateSubnet_Exhaustion(t *testing.T) {
	resetSubnetAllocator()

	// Fill the pool.
	for i := 0; i < 254; i++ {
		if _, err := AllocateSubnet(); err != nil {
			t.Fatalf("unexpected error at iteration %d: %v", i, err)
		}
	}
	if _, err := AllocateSubnet(); !errors.Is(err, ErrSubnetsExhausted) {
		t.Fatalf("expected ErrSubnetsExhausted, got %v", err)
	}
}

func TestReserveSubnet_DetectsCollision(t *testing.T) {
	resetSubnetAllocator()

	if err := ReserveSubnet(42); err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	if err := ReserveSubnet(42); err == nil {
		t.Fatalf("expected error reserving already-claimed subnet, got nil")
	}
}

func TestSubnetFromHostIP(t *testing.T) {
	cases := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"10.0.42.1", 42, false},
		{"10.0.1.1", 1, false},
		{"10.0.254.1", 254, false},
		{"10.1.0.1", 0, true},
		{"192.168.1.1", 0, true},
		{"not-an-ip", 0, true},
	}
	for _, tc := range cases {
		got, err := subnetFromHostIP(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got %d", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestAllocateSubnet_ConcurrentNoDuplicates(t *testing.T) {
	resetSubnetAllocator()

	var wg sync.WaitGroup
	const n = 50
	results := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			s, err := AllocateSubnet()
			if err != nil {
				t.Errorf("goroutine %d: %v", idx, err)
				return
			}
			results[idx] = s
		}(i)
	}
	wg.Wait()

	seen := map[int]struct{}{}
	for _, s := range results {
		if _, dup := seen[s]; dup {
			t.Fatalf("duplicate subnet %d under concurrent allocate", s)
		}
		seen[s] = struct{}{}
	}
}
