//go:build !darwin && !linux

package mux

// procStart is unsupported here; liveness falls back to the pid alone.
func procStart(pid int) string { return "" }
