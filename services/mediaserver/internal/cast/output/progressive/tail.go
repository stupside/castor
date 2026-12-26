package progressive

import (
	"context"
	"io"
	"net/http"
)

// tailFor reads the current run from where it begins for a whole response, else from the byte sv starts at.
func (s *Stream) tailFor(ctx context.Context, sv served) (*joinedTail, error) {
	r := s.run.Load()
	if sv.code != http.StatusOK || r.from == 0 {
		return s.tailAt(ctx, r, sv.start)
	}
	t, err := s.tailAt(ctx, r, r.from)
	t.prefix = r.tables
	return t, err
}

// tailAt reads r from offset, across into its successor.
func (s *Stream) tailAt(ctx context.Context, r *run, offset int64) (*joinedTail, error) {
	t := &joinedTail{s: s, run: r, ctx: ctx, pos: offset}
	if r.next != nil && offset >= r.next.at {
		t.switched = true
		cur, err := r.next.spool.TailAt(ctx, offset-r.next.at)
		t.cur = cur
		return t, err
	}
	cur, err := r.spool.TailAt(ctx, offset)
	t.cur = cur
	return t, err
}

// joinedTail fails with errRestarted once a seek replaces its run.
type joinedTail struct {
	s        *Stream
	run      *run
	ctx      context.Context
	cur      io.ReadCloser
	pos      int64
	switched bool
	// prefix is given before the byte at pos, and not counted in it.
	prefix []byte
}

func (t *joinedTail) current() (*run, bool) {
	r := t.s.run.Load()
	return r, r.fetch == t.run.fetch
}

func (t *joinedTail) Read(p []byte) (int, error) {
	r, ok := t.current()
	if !ok {
		return 0, errRestarted
	}
	if len(t.prefix) > 0 {
		n := copy(p, t.prefix)
		t.prefix = t.prefix[n:]
		return n, nil
	}
	if next := r.next; next != nil && !t.switched {
		if t.pos >= next.at {
			if err := t.carryOn(next); err != nil {
				return 0, err
			}
		} else {
			p = p[:min(int64(len(p)), next.at-t.pos)]
		}
	}
	n, err := t.cur.Read(p)
	t.pos += int64(n)
	if _, ok := t.current(); !ok && err != nil {
		return n, errRestarted
	}
	return n, err
}

func (t *joinedTail) carryOn(next *successor) error {
	_ = t.cur.Close()
	cur, err := next.spool.TailAt(t.ctx, t.pos-next.at)
	t.cur, t.switched = cur, true
	return err
}

func (t *joinedTail) Close() error {
	if t.cur == nil {
		return nil
	}
	return t.cur.Close()
}
