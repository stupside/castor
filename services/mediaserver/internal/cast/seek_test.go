package cast

import (
	"net/url"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestTheDeviceMakesTheSeekOrIsStoppedBeforeCastorDoes(t *testing.T) {
	for name, asks := range map[string]bool{"it asks for the stream there": true, "it does not": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				line := lend.NewLine()
				t.Cleanup(line.Leave)
				asked := new(playback.SeekConfirmation)
				var order []string
				go func() {
					for {
						var cmd *mediav1.DeviceCommand
						select {
						case cmd = <-line.Outbox():
						case <-line.Done():
							return
						}
						call := cmd.GetCall()
						switch {
						case call.GetSeek() != nil:
							order = append(order, "seek")
							if asks {
								asked.Requested(20 * time.Minute)
							}
						case call.GetStop() != nil:
							order = append(order, "stop")
						}
						line.Answer(&mediav1.AnswerRequest{CommandId: call.GetId(), Answer: &mediav1.AnswerRequest_Done_{Done: &mediav1.AnswerRequest_Done{}}})
					}
				}()
				c := &cast{ctx: t.Context(), seeks: make(chan recovery.Seek)}
				d := lend.NewDevice(line, media.Capabilities{}, func() {}, func(*castorv1.Playhead) {})
				c.device.Store(d)
				go func() {
					select {
					case s := <-c.seeks:
						s.Accepted <- s.Leaving()
						order = append(order, "cut")
					case <-line.Done():
					}
				}()
				ctx := t.Context()
				_ = d.Play(ctx, playback.Request{
					URL:    &url.URL{Scheme: "http", Host: "castor"},
					Stream: playback.Progressive(media.MPEGTS, playback.Finite(time.Hour), true),
					Seeks:  asked,
				})
				if err := c.seek(ctx, 20*time.Minute); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				want := []string{"seek", "stop", "cut"}
				if asks {
					want = want[:1]
				}
				if !slices.Equal(order, want) {
					t.Errorf("the seek went %v, want %v", order, want)
				}
			})
		})
	}
}
