// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"komarugram/pkg/program"
)

// From linux/input-event-codes.h and linux/uinput.h.
const (
	evSyn = 0x00
	evKey = 0x01
	evRel = 0x02
	evAbs = 0x03

	synReport = 0
	absX      = 0x00
	absY      = 0x01
	relWheel  = 0x08

	btnLeft   = 0x110
	btnRight  = 0x111
	btnMiddle = 0x112

	busVirtual = 0x06

	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetRelBit  = 0x40045566
	uiSetAbsBit  = 0x40045567
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
)

// uinputSetup is struct uinput_setup.
type uinputSetup struct {
	bustype, vendor, product, version uint16
	name                              [80]byte
	ffEffectsMax                      uint32
}

// uinputAbsSetup is struct uinput_abs_setup.
type uinputAbsSetup struct {
	code uint16
	_    uint16
	// value, minimum, maximum, fuzz, flat, resolution: struct input_absinfo.
	info [6]int32
}

// inputEvent is struct input_event.
type inputEvent struct {
	time  unix.Timeval
	kind  uint16
	code  uint16
	value int32
}

// iow is _IOW('U', nr, size).
func iow(nr, size uintptr) uintptr {
	return 1<<30 | size<<16 | 'U'<<8 | nr
}

var buttons = map[string]uint16{"left": btnLeft, "right": btnRight, "middle": btnMiddle}

// device is the mouse made through /dev/uinput.
type device struct {
	f *os.File
}

func run(size string, ox, oy int, settle time.Duration, actions []action) error {
	w, h, err := screenSize(size)
	if err != nil {
		return err
	}
	d, err := newDevice(w, h)
	if err != nil {
		return err
	}
	defer d.close()
	time.Sleep(settle)
	// Where the pointer is, as far as this mouse knows: glide starts there.
	x, y := -1, -1
	point := func(px, py int) (int, int, error) {
		px, py = px+ox, py+oy
		if px < 0 || py < 0 || px >= w || py >= h {
			return 0, 0, fmt.Errorf("%d,%d is off the screen of %dx%d", px, py, w, h)
		}
		return px, py, nil
	}
	for _, a := range actions {
		switch a.name {
		case "move":
			px, py, err := point(a.args[0], a.args[1])
			if err != nil {
				return err
			}
			if err := d.move(px, py); err != nil {
				return err
			}
			x, y = px, py
		case "glide":
			px, py, err := point(a.args[0], a.args[1])
			if err != nil {
				return err
			}
			if x < 0 {
				return fmt.Errorf("glide needs a move before it")
			}
			// Steps of a frame at 60 Hz, the last one at the point.
			total := time.Duration(a.args[2]) * time.Millisecond
			steps := max(1, int(total/(16*time.Millisecond)))
			for i := 1; i <= steps; i++ {
				if err := d.move(x+(px-x)*i/steps, y+(py-y)*i/steps); err != nil {
					return err
				}
				time.Sleep(total / time.Duration(steps))
			}
			x, y = px, py
		case "click":
			if err := d.button(a.button, true); err != nil {
				return err
			}
			time.Sleep(40 * time.Millisecond)
			if err := d.button(a.button, false); err != nil {
				return err
			}
		case "down", "up":
			if err := d.button(a.button, a.name == "down"); err != nil {
				return err
			}
		case "wheel":
			if err := d.wheel(a.args[0]); err != nil {
				return err
			}
		case "sleep":
			time.Sleep(time.Duration(a.args[0]) * time.Millisecond)
		}
		// Each action reaches the client as events of its own.
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

func newDevice(w, h int) (*device, error) {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%w (is /dev/uinput writable by this user? getfacl /dev/uinput)", err)
	}
	fd := int(f.Fd())
	set := func(req uint, v int) error { return unix.IoctlSetInt(fd, req, v) }
	steps := []struct {
		req uint
		v   int
	}{
		{uiSetEvBit, evKey}, {uiSetEvBit, evAbs}, {uiSetEvBit, evRel},
		{uiSetKeyBit, btnLeft}, {uiSetKeyBit, btnRight}, {uiSetKeyBit, btnMiddle},
		{uiSetRelBit, relWheel},
		{uiSetAbsBit, absX}, {uiSetAbsBit, absY},
	}
	for _, s := range steps {
		if err := set(s.req, s.v); err != nil {
			f.Close()
			return nil, fmt.Errorf("uinput: %w", err)
		}
	}
	for code, top := range map[uint16]int{absX: w - 1, absY: h - 1} {
		abs := uinputAbsSetup{code: code, info: [6]int32{1: 0, 2: int32(top)}}
		if err := ioctl(fd, iow(4, unsafe.Sizeof(abs)), unsafe.Pointer(&abs)); err != nil {
			f.Close()
			return nil, fmt.Errorf("uinput: UI_ABS_SETUP: %w", err)
		}
	}
	setup := uinputSetup{bustype: busVirtual, vendor: 0x4b47, product: 0x0001, version: 1}
	copy(setup.name[:], "komarugram uinput-pointer")
	if err := ioctl(fd, iow(3, unsafe.Sizeof(setup)), unsafe.Pointer(&setup)); err != nil {
		f.Close()
		return nil, fmt.Errorf("uinput: UI_DEV_SETUP: %w", err)
	}
	if err := ioctl(fd, uiDevCreate, nil); err != nil {
		f.Close()
		return nil, fmt.Errorf("uinput: UI_DEV_CREATE: %w", err)
	}
	return &device{f: f}, nil
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

func (d *device) close() {
	ioctl(int(d.f.Fd()), uiDevDestroy, nil)
	d.f.Close()
}

// emit writes events, and the report that ends them.
func (d *device) emit(events ...inputEvent) error {
	events = append(events, inputEvent{kind: evSyn, code: synReport})
	size := int(unsafe.Sizeof(inputEvent{}))
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&events[0])), size*len(events))
	_, err := d.f.Write(buf)
	return err
}

func (d *device) move(x, y int) error {
	return d.emit(inputEvent{kind: evAbs, code: absX, value: int32(x)}, inputEvent{kind: evAbs, code: absY, value: int32(y)})
}

func (d *device) button(name string, pressed bool) error {
	v := int32(0)
	if pressed {
		v = 1
	}
	return d.emit(inputEvent{kind: evKey, code: buttons[name], value: v})
}

func (d *device) wheel(notches int) error {
	step := int32(1)
	if notches < 0 {
		step, notches = -1, -notches
	}
	for range notches {
		if err := d.emit(inputEvent{kind: evRel, code: relWheel, value: step}); err != nil {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

// geometry is a line of kscreen-doctor -o: "Geometry: X,Y WxH".
var geometry = regexp.MustCompile(`Geometry: (-?\d+),(-?\d+) (\d+)x(\d+)`)

// screenSize is size, WIDTHxHEIGHT, or the box around the outputs that
// kscreen-doctor tells of.
func screenSize(size string) (int, int, error) {
	if size != "" {
		var w, h int
		if _, err := fmt.Sscanf(size, "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
			return 0, 0, fmt.Errorf("-size is WIDTHxHEIGHT, not %q", size)
		}
		return w, h, nil
	}
	out, err := program.Command("kscreen-doctor", "-o").Output()
	if err != nil {
		return 0, 0, fmt.Errorf("kscreen-doctor -o: %w; give the screen's size with -size", err)
	}
	// Its colors are escapes around the words.
	text := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(string(out), "")
	w, h := 0, 0
	enabled := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Output:"):
			enabled = false
		case line == "enabled":
			enabled = true
		case enabled:
			if m := geometry.FindStringSubmatch(line); m != nil {
				x, _ := strconv.Atoi(m[1])
				y, _ := strconv.Atoi(m[2])
				mw, _ := strconv.Atoi(m[3])
				mh, _ := strconv.Atoi(m[4])
				w, h = max(w, x+mw), max(h, y+mh)
			}
		}
	}
	if w == 0 || h == 0 {
		return 0, 0, fmt.Errorf("kscreen-doctor -o told of no enabled output; give the screen's size with -size")
	}
	return w, h, nil
}
