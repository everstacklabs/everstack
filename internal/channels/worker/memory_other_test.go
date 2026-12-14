//go:build !linux

package worker

const canExhaust = false

func exhaustWorker() {}
