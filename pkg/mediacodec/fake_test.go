// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// fake is a decoder as the system's are to those who use them: it has a few
// buffers, puts nothing out until it holds delay samples, and gives what it
// decoded in the order it shows. What a sample decodes to is made of its
// time.
type fake struct {
	t      *testing.T
	delay  int
	inputs []int
	// queued are the times of the samples not put out, end once told.
	queued []time.Duration
	end    bool
	out    map[int]output
	// sent are the samples since the start or the last flush.
	sent [][]byte
	// layout and rate are of what is put out, make is its content.
	layout         layout
	rate, channels int
	make           func(at time.Duration) []byte
	// fail is what output returns, dead has it do nothing.
	fail   error
	dead   bool
	closed bool
}

func newFake(t *testing.T, delay int) *fake {
	f := &fake{t: t, delay: delay}
	f.reset()
	return f
}

func (f *fake) reset() {
	f.inputs, f.queued, f.end, f.sent, f.out = []int{0, 1, 2, 3}, nil, false, nil, map[int]output{}
}

func (f *fake) input(time.Duration) (int, error) {
	if len(f.inputs) == 0 || f.dead {
		return -1, nil
	}
	i := f.inputs[0]
	f.inputs = f.inputs[1:]
	return i, nil
}

func (f *fake) queue(index int, data []byte, at time.Duration, end bool) error {
	if slices.Contains(f.inputs, index) || f.end {
		f.t.Errorf("sample in buffer %d, which is not the caller's, or after the end", index)
	}
	f.end = end
	if len(data) > 0 {
		f.sent = append(f.sent, slices.Clone(data))
		f.queued = append(f.queued, at)
	}
	// Taken at once.
	f.inputs = append(f.inputs, index)
	return nil
}

func (f *fake) output(wait time.Duration) (output, error) {
	if f.fail != nil {
		return output{index: -1}, f.fail
	}
	if len(f.out) > 1 {
		f.t.Errorf("%d output buffers are not given back", len(f.out))
	}
	if f.dead || len(f.queued) <= f.delay && !f.end {
		return output{index: -1}, nil
	}
	index := 7 + len(f.out)
	if len(f.queued) == 0 {
		o := output{index: index, end: true}
		f.out[index] = o
		return o, nil
	}
	at := slices.Min(f.queued)
	f.queued = slices.DeleteFunc(f.queued, func(t time.Duration) bool { return t == at })
	o := output{index: index, size: len(f.make(at)), at: at.Truncate(time.Microsecond)}
	f.out[index] = o
	return o, nil
}

func (f *fake) data(o output) ([]byte, error) {
	if _, ok := f.out[o.index]; !ok {
		return nil, errors.New("not an output buffer of the caller's")
	}
	return f.make(o.at), nil
}

func (f *fake) release(index int, _ bool) error {
	if _, ok := f.out[index]; !ok {
		f.t.Errorf("output buffer %d released twice", index)
	}
	delete(f.out, index)
	return nil
}

func (f *fake) picture() (layout, error) { return f.layout, nil }
func (f *fake) sound() (int, int, error) { return f.rate, f.channels, nil }
func (f *fake) flush() error             { f.reset(); return nil }
func (f *fake) close()                   { f.closed = true }
