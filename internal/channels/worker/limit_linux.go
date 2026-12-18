package worker

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// Limit growth relative to the already mapped executable and Go runtime
// reservations (including race-detector shadow memory). GOMEMLIMIT alone
// is advisory. Only the disposable provider process gets this hard ceiling.
func limitMemory() bool {
	stat, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return false
	}
	pages, _, ok := strings.Cut(string(stat), " ")
	n, err := strconv.ParseUint(pages, 10, 64)
	if err != nil || !ok {
		return false
	}
	var limit syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_AS, &limit) != nil {
		return false
	}
	ceiling := n*uint64(os.Getpagesize()) + (256 << 20)
	if limit.Cur > ceiling {
		limit.Cur = ceiling
	}
	limit.Max = limit.Cur
	return syscall.Setrlimit(syscall.RLIMIT_AS, &limit) == nil
}
