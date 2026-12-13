package browse

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/stupside/castor/cmd/castor/internal/browse/tmdb"
)

type failing struct {
	shelf
	posters, details atomic.Int32
}

func (f *failing) Poster(context.Context, string) (io.ReadCloser, error) {
	f.posters.Add(1)
	return nil, errors.New("down")
}

func (f *failing) Details(context.Context, tmdb.Media, int) (*tmdb.Details, error) {
	f.details.Add(1)
	return nil, errors.New("down")
}

func TestAFailedPosterOrDetailFetchIsNotRetriedOnTheNextHover(t *testing.T) {
	c := &failing{}
	in := newInspector(t.Context(), c)
	r := tmdb.SearchResult{ID: 1, MediaType: tmdb.MediaMovie, PosterPath: "/p.jpg"}

	for range 3 {
		if cmd := in.loadPoster(r); cmd != nil {
			in.update(cmd(), &r)
		}
		if cmd := in.loadDetails(r); cmd != nil {
			in.update(cmd(), &r)
		}
	}
	if c.posters.Load() != 1 || c.details.Load() != 1 {
		t.Fatalf("fetched the poster %d and details %d times, want once each", c.posters.Load(), c.details.Load())
	}
}

func TestPosterPreservesHalfBlockColorsAndGeometry(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, posterCols, 2*posterRows))
	upper, lower := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	for y := range 2 * posterRows {
		for x := range posterCols {
			if y%2 == 0 {
				src.SetRGBA(x, y, upper)
			} else {
				src.SetRGBA(x, y, lower)
			}
		}
	}
	var body bytes.Buffer
	if err := png.Encode(&body, src); err != nil {
		t.Fatal(err)
	}
	got, err := renderPoster(&body)
	if err != nil {
		t.Fatal(err)
	}
	cell := ansi.Style{}.BackgroundColor(upper).ForegroundColor(lower).String() + "▄"
	row := strings.Repeat(cell, posterCols) + ansi.ResetStyle + "\n"
	if got != strings.Repeat(row, posterRows) {
		t.Errorf("unexpected poster colors or layout, got %d cells", strings.Count(got, "▄"))
	}
}

func TestPosterRejectsInvalidOrOversizedImages(t *testing.T) {
	var wide, small bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 4097, 1))); err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]io.Reader{
		"invalid":    strings.NewReader("invalid image"),
		"dimensions": &wide,
		"download":   io.MultiReader(&small, bytes.NewReader(make([]byte, 8<<20))),
	} {
		t.Run(name, func(t *testing.T) {
			if poster, err := renderPoster(input); err == nil || poster != "" {
				t.Errorf("expected a rejected poster, got %d bytes and %v", len(poster), err)
			}
		})
	}
}
