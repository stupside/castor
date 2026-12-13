package ffmpeg

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsCrashRequiresANativeException(t *testing.T) {
	for _, tt := range []struct {
		code  windows.NTStatus
		crash bool
	}{
		{windows.STATUS_ACCESS_VIOLATION, true},
		{windows.STATUS_ILLEGAL_INSTRUCTION, true},
		{windows.STATUS_INTEGER_DIVIDE_BY_ZERO, true},
		{windows.STATUS_FLOAT_DIVIDE_BY_ZERO, true},
		{windows.STATUS_STACK_OVERFLOW, true},
		{windows.STATUS_HEAP_CORRUPTION, true},
		{windows.STATUS_CONTROL_C_EXIT, false},
		{windows.STATUS_NO_MEMORY, false},
		{windows.STATUS_ACCESS_DENIED, false},
		{1, false},
		{139, false},
	} {
		e := Evidence{ExitStatus: int(tt.code)}
		if e.Crashed() != tt.crash {
			t.Errorf("Crashed(%#x) = %t, want %t", uint32(tt.code), e.Crashed(), tt.crash)
		}
	}
}
