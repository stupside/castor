package ffmpeg

import "golang.org/x/sys/windows"

// Crashed recognizes native exception codes. Ordinary ffmpeg failures can also
// have the high bit set, so only specific exceptions implicate the encoder.
func (e Evidence) Crashed() bool {
	switch windows.NTStatus(e.ExitStatus) {
	case windows.STATUS_ACCESS_VIOLATION, windows.STATUS_ILLEGAL_INSTRUCTION,
		windows.STATUS_INTEGER_DIVIDE_BY_ZERO, windows.STATUS_FLOAT_DIVIDE_BY_ZERO,
		windows.STATUS_STACK_OVERFLOW, windows.STATUS_HEAP_CORRUPTION:
		return true
	}
	return false
}
