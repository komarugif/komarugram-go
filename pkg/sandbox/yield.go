// SPDX-License-Identifier: Unlicense OR MIT

package sandbox

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Yielding returns module with visits to the host put into its loops: it calls
// the function it imports as name of from, which takes nothing and has nothing to
// do, once in so many turns of them. Of a module that imports nothing, whose from and
// name are empty, the loops ask for no more memory instead, which wazero does in Go
// and which changes nothing; a recognizer of speech fell a second further behind
// that way.
//
// Go stops the whole program to collect garbage, and waits for every goroutine to
// come to a point where it can be stopped. Compiled WebAssembly has none: a call
// that takes two seconds holds every window for two seconds. The decoders' calls
// are short; a module whose calls are not goes through here. wazero can check for
// the end of a context in each loop, which comes back to Go as well, but at every
// turn: it made a recognizer of speech four times slower.
//
// Only the loops that have a loop or a call in them are changed: the innermost,
// where the work is done, run as fast as they did, and are short.
func Yielding(module []byte, from, name string, every int32) ([]byte, error) {
	if len(module) < 8 || every <= 0 {
		return nil, errYield("no module")
	}
	out := append([]byte(nil), module[:8]...)
	var types []int // the results of each type
	host, results, globals := -1, 0, 0
	grow, memory := from == "" && name == "", false
	changed := false
	r := reader{b: module, at: 8}
	for r.at < len(r.b) {
		id := r.byte()
		body := r.take(int(r.u32()))
		if r.failed {
			return nil, errYield("a section is cut short")
		}
		s := reader{b: body}
		switch id {
		case 1:
			for range s.u32() {
				if s.byte() != 0x60 {
					return nil, errYield("a type that is no function")
				}
				params := s.u32()
				s.take(int(params))
				n := s.u32()
				s.take(int(n))
				if params > 0 {
					types = append(types, -1)
				} else {
					types = append(types, int(n))
				}
			}
		case 2:
			functions := 0
			for range s.u32() {
				if s.failed {
					break
				}
				of, what := s.take(int(s.u32())), s.take(int(s.u32()))
				switch kind := s.byte(); kind {
				case 0:
					t := int(s.u32())
					if string(of) == from && string(what) == name && t < len(types) && types[t] >= 0 {
						host, results = functions, types[t]
					}
					functions++
				case 1:
					s.byte()
					s.limits()
				case 2:
					s.limits()
					memory = true
				case 3:
					s.take(2)
					globals++
				default:
					return nil, errYield("an import of an unknown kind")
				}
			}
		case 5:
			memory = memory || s.u32() > 0
		case 6:
			// One more global counts the turns, after those there are.
			n := s.u32()
			if s.failed {
				break
			}
			globals += int(n)
			body = append(leb(n+1), s.b[s.at:]...)
			body = append(body, 0x7f, 1, 0x41)
			body = append(appendSigned(body, int64(every)), 0x0b)
		case 10:
			visit := []byte{0x41, 0, 0x40, 0, 0x1a} // i32.const 0, memory.grow, drop
			switch {
			case grow && !memory:
				return nil, errYield("it has no memory")
			case !grow && host < 0:
				return nil, errYield("it imports no " + from + "." + name)
			case !grow:
				visit = append([]byte{0x10}, leb(uint32(host))...) // call
				for range results {
					visit = append(visit, 0x1a) // drop
				}
			}
			visit = yieldCode(uint32(globals), visit, every)
			n := s.u32()
			body = leb(n)
			for range n {
				code := s.take(int(s.u32()))
				if s.failed {
					break
				}
				more, err := yieldFunction(code, visit)
				if err != nil {
					return nil, err
				}
				body = append(append(body, leb(uint32(len(more)))...), more...)
			}
			changed = true
		}
		if s.failed {
			return nil, errYield(fmt.Sprintf("section %d is malformed", id))
		}
		out = append(append(append(out, id), leb(uint32(len(body)))...), body...)
	}
	if !changed || globals == 0 {
		return nil, errYield("it has no code, or no globals")
	}
	return out, nil
}

func errYield(why string) error { return errors.New("sandbox: yielding: " + why) }

// yieldCode counts a turn, and does visit at the last of them.
func yieldCode(counter uint32, visit []byte, every int32) []byte {
	b := append([]byte{0x23}, leb(counter)...) // global.get
	b = append(b, 0x41, 1, 0x6b, 0x24)         // i32.const 1, i32.sub, global.set
	b = append(b, leb(counter)...)
	b = append(append(b, 0x23), leb(counter)...)
	b = append(b, 0x45, 0x04, 0x40, 0x41) // i32.eqz, if, i32.const
	b = appendSigned(b, int64(every))
	b = append(append(b, 0x24), leb(counter)...)
	return append(append(b, visit...), 0x0b) // end
}

// yieldFunction puts visit at the head of the loops of a function that have a
// loop or a call in them.
func yieldFunction(code, visit []byte) ([]byte, error) {
	r := reader{b: code}
	for range r.u32() {
		r.u32()
		r.byte()
	}
	type block struct {
		loop  bool
		body  int
		outer bool
	}
	open := []block{{}}
	var heads []int
	within := func() {
		for i := range open {
			open[i].outer = true
		}
	}
	for len(open) > 0 && !r.failed {
		switch op := r.byte(); op {
		case 0x02, 0x03, 0x04:
			if op == 0x03 {
				within()
			}
			r.signed()
			open = append(open, block{loop: op == 0x03, body: r.at})
		case 0x0b:
			if b := open[len(open)-1]; b.loop && b.outer {
				heads = append(heads, b.body)
			}
			open = open[:len(open)-1]
		case 0x10, 0x12:
			within()
			r.u32()
		case 0x11, 0x13:
			within()
			r.u32()
			r.u32()
		default:
			if !r.skip(op) {
				return nil, errYield(fmt.Sprintf("unknown instruction %#x", op))
			}
		}
	}
	if r.failed || r.at != len(code) {
		return nil, errYield("a function is malformed")
	}
	// Loops end from the inside out: their heads are put in order.
	at := map[int]bool{}
	for _, h := range heads {
		at[h] = true
	}
	out := make([]byte, 0, len(code)+len(heads)*len(visit))
	last := 0
	for i := range code {
		if at[i] {
			out = append(append(out, code[last:i]...), visit...)
			last = i
		}
	}
	return append(out, code[last:]...), nil
}

// reader reads a module; what it reads past the end has it failed.
type reader struct {
	b      []byte
	at     int
	failed bool
}

func (r *reader) take(n int) []byte {
	if r.failed || n < 0 || n > len(r.b)-r.at {
		r.failed = true
		return nil
	}
	r.at += n
	return r.b[r.at-n : r.at]
}

func (r *reader) byte() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u32() uint32 { return uint32(r.unsigned()) }

func (r *reader) unsigned() uint64 {
	v, n := binary.Uvarint(r.b[r.at:])
	if n <= 0 {
		r.failed = true
		return 0
	}
	r.at += n
	return v
}

// signed skips a signed number, or the type of a block, which is one.
func (r *reader) signed() {
	for r.byte()&0x80 != 0 && !r.failed {
	}
}

func (r *reader) limits() {
	flags := r.byte()
	r.unsigned()
	if flags&1 != 0 {
		r.unsigned()
	}
}

// skip passes over what follows instruction op, other than those of blocks and
// calls; false for one it does not know, those of threads among them.
func (r *reader) skip(op byte) bool {
	memory := func() { r.u32(); r.unsigned() }
	switch {
	case op <= 0x01, op == 0x05, op == 0x0f, op == 0x1a, op == 0x1b, op >= 0x45 && op <= 0xc4, op == 0xd1:
	case op == 0x0c, op == 0x0d, op >= 0x20 && op <= 0x26, op == 0xd2:
		r.u32()
	case op == 0x0e:
		for range uint64(r.u32()) + 1 {
			if r.u32(); r.failed {
				break
			}
		}
	case op == 0x1c:
		r.take(int(r.u32()))
	case op >= 0x28 && op <= 0x3e:
		memory()
	case op == 0x3f, op == 0x40:
		r.byte()
	case op == 0x41, op == 0x42, op == 0xd0:
		r.signed()
	case op == 0x43:
		r.take(4)
	case op == 0x44:
		r.take(8)
	case op == 0xfc:
		switch sub := r.u32(); {
		case sub <= 7:
		case sub == 8, sub == 10, sub == 12, sub == 14:
			r.u32()
			r.u32()
		case sub <= 17:
			r.u32()
		default:
			return false
		}
	case op == 0xfd:
		switch sub := r.u32(); {
		case sub <= 11, sub == 92, sub == 93:
			memory()
		case sub == 12, sub == 13:
			r.take(16)
		case sub >= 21 && sub <= 34:
			r.byte()
		case sub >= 84 && sub <= 91:
			memory()
			r.byte()
		case sub > 0x113:
			return false
		}
	default:
		return false
	}
	return true
}

func leb(v uint32) []byte { return binary.AppendUvarint(nil, uint64(v)) }

// appendSigned appends v as signed LEB128.
func appendSigned(b []byte, v int64) []byte {
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 && c&0x40 == 0 || v == -1 && c&0x40 != 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}
