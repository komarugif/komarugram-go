// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"log"
	"strconv"
	"sync"

	"gio-mw/token"
	"gio-mw/widget/slider"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/voice"
)

// callSoundPanel is by the card of a call: how loud the other side is, and,
// where the system lets a program choose, the microphone and the speaker.
type callSoundPanel struct {
	invalidate  func()
	preferences *preferences.Store
	// devices is voice.Devices, or a test's.
	devices func() (microphones, speakers []voice.Device, err error)

	open   bool
	press  byte
	volume *slider.Slider
	list   layout.List
	chosen model.CallSound
	asked  bool // the volume is of a call that goes on

	mu   sync.Mutex
	rows []callDevice
}

// callDevice is a line of the panel: a title, or a device to choose.
type callDevice struct {
	voice.Device
	title   string
	speaker bool
	click   *surface
}

const (
	callVolumeStep = 10
	callVolumeMost = 200
	callDeviceRow  = 40
)

func (s *callSoundPanel) setup(invalidate func(), store *preferences.Store) {
	s.invalidate, s.preferences, s.devices = invalidate, store, voice.Devices
}

// reset is for the next call: the devices are those kept, the volume as it
// comes.
func (s *callSoundPanel) reset(source model.Caller) {
	s.open = false
	if s.asked || s.preferences == nil {
		return
	}
	s.asked = true
	g := s.preferences.Global()
	s.chosen = model.CallSound{Microphone: g.CallMicrophone, Speaker: g.CallSpeaker, Volume: 100}
	source.SetCallSound(s.chosen)
}

// toggle opens the panel, and looks for the devices anew, or closes it.
func (s *callSoundPanel) toggle() {
	s.open = !s.open
	if !s.open || s.devices == nil {
		return
	}
	go func() {
		defer crash.Recover("devices of a call", nil)
		microphones, speakers, err := s.devices()
		if err != nil {
			log.Printf("call: devices: %v", err)
		}
		var rows []callDevice
		add := func(title string, speaker bool, of []voice.Device) {
			if len(of) == 0 {
				return
			}
			rows = append(rows, callDevice{title: title})
			for _, d := range append([]voice.Device{{}}, of...) {
				rows = append(rows, callDevice{Device: d, speaker: speaker, click: new(surface)})
			}
		}
		add("call.microphone", false, microphones)
		add("call.speakers", true, speakers)
		s.mu.Lock()
		s.rows = rows
		s.mu.Unlock()
		if s.invalidate != nil {
			s.invalidate()
		}
	}()
}

// layout draws the panel, width wide and at most room high, at where place puts
// one of its size.
func (s *callSoundPanel) layout(gtx layout.Context, source model.Caller, width, room int, l localization.Catalog, place func(image.Point) image.Point) {
	if !s.open {
		return
	}
	if s.volume == nil {
		var steps []int
		for v := callVolumeStep; v <= callVolumeMost; v += callVolumeStep {
			steps = append(steps, v)
		}
		s.volume = slider.StandardSlider(steps, 100, func(v int) {
			s.chosen.Volume = v
			s.asked = false
			source.SetCallSound(s.chosen)
		})
	}
	if s.chosen.Volume != 0 && s.volume.GetValue() != s.chosen.Volume {
		s.volume.SetValue(s.chosen.Volume)
	}
	s.mu.Lock()
	rows := s.rows
	s.mu.Unlock()
	for _, r := range rows {
		if r.click == nil || !r.click.Clicked(gtx) {
			continue
		}
		if r.speaker {
			s.chosen.Speaker = r.ID
		} else {
			s.chosen.Microphone = r.ID
		}
		source.SetCallSound(s.chosen)
		if s.preferences != nil {
			if err := s.preferences.SetCallDevices(s.chosen.Microphone, s.chosen.Speaker); err != nil {
				log.Printf("call: keep the devices: %v", err)
			}
		}
	}

	sc := scheme(gtx)
	macro := op.Record(gtx.Ops)
	inner := gtx
	inner.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(0, room))}
	dims := layout.Inset{Top: 12, Bottom: 8}.Layout(inner, func(gtx layout.Context) layout.Dimensions {
		s.list.Axis = layout.Vertical
		return s.list.Layout(gtx, len(rows)+1, func(gtx layout.Context, i int) layout.Dimensions {
			if i == 0 {
				return s.layoutVolume(gtx, l)
			}
			return s.layoutRow(gtx, rows[i-1], l)
		})
	})
	content := macro.Stop()

	size := image.Pt(width, dims.Size.Y)
	defer op.Offset(place(size)).Push(gtx.Ops).Pop()
	drawShadow(gtx, image.Rectangle{Max: size}, gtx.Dp(16), menuShadow)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops).Pop()
	fillRounded(gtx, sc.SurfaceContainerHigh, size, gtx.Dp(16))
	event.Op(gtx.Ops, &s.press)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &s.press, Kinds: pointer.Press | pointer.Release | pointer.Drag}); !ok {
			break
		}
	}
	content.Add(gtx.Ops)
}

func (s *callSoundPanel) layoutVolume(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layout.Inset{Left: 16, Right: 16, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				text := l.T("call.volume") + " · " + strconv.Itoa(s.chosen.Volume) + " %"
				return label(gtx, text, token.TypestyleTitleSmall, scheme(gtx).Surface.OnColor, 1)
			}),
			layout.Rigid(s.volume.Layout),
		)
	})
}

func (s *callSoundPanel) layoutRow(gtx layout.Context, r callDevice, l localization.Catalog) layout.Dimensions {
	sc, pad := scheme(gtx), gtx.Dp(16)
	width := gtx.Constraints.Max.X
	if r.click == nil {
		return layout.Inset{Left: 16, Right: 16, Top: 8, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T(r.title), token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
		})
	}
	name, on := r.Name, s.chosen.Microphone == r.ID
	if r.speaker {
		on = s.chosen.Speaker == r.ID
	}
	if r.ID == "" {
		name = l.T("call.device_default")
	}
	row, content := image.Pt(width, gtx.Dp(callDeviceRow)), sc.Surface.OnColor
	return r.click.Layout(gtx, row, surfaceStyle{background: content.SetOpacity(0), content: content, button: name}, func(gtx layout.Context) layout.Dimensions {
		px := gtx.Dp(20)
		if on {
			offset(gtx, image.Pt(pad, (row.Y-px)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconCheck(gtx, sc.Primary.Color) })
			})
		}
		text := op.Record(gtx.Ops)
		inner := gtx
		inner.Constraints = layout.Constraints{Max: image.Pt(max(0, width-px-3*pad), row.Y)}
		dims := label(inner, name, token.TypestyleBodyMedium, content, 1)
		call := text.Stop()
		return offset(gtx, image.Pt(2*pad+px, (row.Y-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return dims
		})
	})
}
