//go:build linux

package worker

import "runtime"

const canExhaust = true

// The real worker budget must stop this allocation before the enclosing
// container is exhausted. No artificial memory cap is installed by the test.
func exhaustWorker() {
	b := make([]byte, 384<<20)
	runtime.KeepAlive(b)
}
