package expect

import (
	"testing"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/origin"
	"github.com/stupside/castor/e2e/receiver"
)

func TestSmallerNeedsALastPictureBelowTheSources(t *testing.T) {
	// 0 is a tape with no picture.
	for last, passes := range map[int]bool{720: true, 1080: false, 0: false} {
		got := Smaller{}.Judge(judge.Evidence{
			Origin:   &origin.Origin{Stream: origin.Stream{Heights: []int{1080}}},
			Received: receiver.Received{Played: receiver.Measured{Last: last}},
		})
		if (len(got) == 0) != passes {
			t.Errorf("a picture that ended %dp was judged %v, want it to pass %v", last, got, passes)
		}
	}
}
