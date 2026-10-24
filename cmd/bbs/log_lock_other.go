//go:build !unix

package main

// lockLog is a no-op where flock is unavailable; concurrent rotation may then lose history.
func lockLog(string) func() { return func() {} }
