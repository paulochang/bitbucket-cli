//go:build unix

package main

import (
	"os"
	"syscall"
)

// lockLog takes an exclusive advisory lock on path+".lock" so concurrent bbs
// processes rotate and append one at a time. It returns the unlock func; when
// the lock can't be taken it returns a no-op (logging never fails a command).
func lockLog(path string) func() {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return func() {}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
}
