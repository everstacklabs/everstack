//go:build !linux

package worker

// Other self-hosted platforms still get separate processes and a Go heap budget.
func limitMemory() bool { return true }
