package playback

import (
	"testing"
	"time"
)

func TestOnlyARequestForWhereTheDeviceWasSentConfirmsItsSeek(t *testing.T) {
	for at, want := range map[time.Duration]bool{
		time.Minute:                        true,
		time.Minute + 33*time.Millisecond:  true,
		time.Minute - 100*time.Millisecond: true,
		time.Minute + time.Second:          false,
		0:                                  false,
	} {
		var seeks SeekConfirmation
		seeks.Requested(at)
		asked, forget := seeks.Expect(time.Minute)
		select {
		case <-asked:
			t.Fatal("a request made before the seek confirmed it")
		default:
		}
		seeks.Requested(at)
		seeks.Requested(at)
		got := false
		select {
		case <-asked:
			got = true
		default:
		}
		if got != want {
			t.Errorf("a request for %v confirmed a seek to 1m: %t, want %t", at, got, want)
		}
		forget()
	}
}
