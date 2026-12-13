//go:build !windows

package ffmpeg

import "syscall"

// Crashed distinguishes a process crash from an ordinary exit or external termination.
func (e Evidence) Crashed() bool {
	if !e.Signaled {
		return false
	}
	switch syscall.Signal(e.ExitStatus - signalExitBase) {
	case syscall.SIGSEGV, syscall.SIGABRT, syscall.SIGILL, syscall.SIGBUS, syscall.SIGFPE:
		return true
	}
	return false
}
