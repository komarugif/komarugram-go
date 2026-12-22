// SPDX-License-Identifier: Unlicense OR MIT

package voice

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"syscall/js"

	"komarugram/internal/crash"
	"komarugram/pkg/opus"
)

func init() {
	page = func() error {
		if !PageRecords(false) {
			return ErrNoFFmpeg
		}
		return nil
	}
	native, nativeEncode = recordPage, encodePage
}

func inputs(context.Context, string) ([][]string, error) { return nil, nil }

// PageRecords tells whether the page has a microphone and encoders to offer,
// and with video a camera: it has them over HTTPS and on localhost only.
func PageRecords(video bool) bool {
	recording := js.Global().Get("mediaRecording")
	return recording.Truthy() && recording.Call("supported", video).Bool()
}

// PageJob is something web/recorder.js does: its Controls, and what it tells,
// the last of which Next gives an error for, or returns true with.
type PageJob struct {
	Controls js.Value
	reports  chan js.Value
	report   js.Func
}

// StartPage calls the function name of web/recorder.js.
func StartPage(name string, args ...any) *PageJob {
	j := &PageJob{reports: make(chan js.Value, 64)}
	j.report = js.FuncOf(func(_ js.Value, args []js.Value) any {
		select {
		case j.reports <- args[0]:
		default:
			// Nothing is lost while Go is busy with something else.
			go func() {
				defer crash.Recover("page recording", nil)
				j.reports <- args[0]
			}()
		}
		return nil
	})
	j.Controls = js.Global().Get("mediaRecording").Call(name, append(args, j.report)...)
	return j
}

// Reports is what the page tells, each with an op; Problem reads an error.
func (j *PageJob) Reports() <-chan js.Value { return j.reports }

// Close ends the job, done or not.
func (j *PageJob) Close() {
	j.Controls.Call("cancel")
	j.report.Release()
}

// ErrNoEncoder is of a browser that has no encoder to record with.
var ErrNoEncoder = errors.New("the browser has no encoder")

// Problem is the error of a report whose op is "error"; nil for others.
// noCamera is what a missing camera is.
func Problem(report js.Value, noCamera error) error {
	if report.Get("op").String() != "error" {
		return nil
	}
	message := report.Get("message").String()
	err := errors.New("the page stopped recording")
	switch report.Get("reason").String() {
	case "access":
		err = ErrAccess
	case "busy":
		err = ErrBusy
	case "microphone":
		err = ErrMic
	case "encoder":
		err = ErrNoEncoder
	case "camera":
		if noCamera != nil {
			err = noCamera
		}
	}
	return fmt.Errorf("%w: %s", err, message)
}

func recordPage(r *Recorder) (bool, error) {
	job := StartPage("voice")
	defer job.Close()
	r.mu.Lock()
	r.quit = func() { job.Controls.Call("finish") }
	stopped := r.stopped
	r.mu.Unlock()
	if stopped {
		return false, nil
	}
	defer func() {
		r.mu.Lock()
		r.quit = nil
		r.mu.Unlock()
	}()
	var rate resampler
	got := false
	for {
		select {
		case <-r.ctx.Done():
			return got, r.ctx.Err()
		case report := <-job.Reports():
			if err := Problem(report, nil); err != nil {
				return got, err
			}
			if report.Get("op").String() == "done" {
				return got, nil
			}
			data := Bytes(report.Get("bytes"))
			samples := make([]float32, len(data)/4)
			for i := range samples {
				samples[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[4*i:]))
			}
			r.add(rate.to16(samples, report.Get("rate").Int()))
			got = got || len(samples) > 0
		}
	}
}

// encodePage writes pcm to path as Opus in OGG, encoded by the browser.
func encodePage(ctx context.Context, pcm []int16, path string) error {
	data := make([]byte, 2*len(pcm))
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(data[2*i:], uint16(s))
	}
	samples := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(samples, data)
	job := StartPage("encode", samples, Rate)
	defer job.Close()
	var report js.Value
	select {
	case report = <-job.Reports():
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := Problem(report, nil); err != nil {
		return fmt.Errorf("encode voice: %w", err)
	}
	packets := ReadPackets(report.Get("packets"))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := opus.WriteOGG(f, packets.OpusHead(Rate), packets.Data, int64(len(pcm))); err != nil {
		f.Close()
		return fmt.Errorf("encode voice: %w", err)
	}
	return f.Close()
}

// Packets are what an encoder of the page made.
type Packets struct {
	Codec string
	// Config is the decoder's, in the form of the codec, if it was told.
	Config []byte
	Data   [][]byte
	Keys   []bool
	// Times are when the packets start, and Lengths how long they last, in
	// microseconds.
	Times, Lengths []float64
}

// ReadPackets takes them from a report.
func ReadPackets(v js.Value) Packets {
	p := Packets{Codec: v.Get("codec").String()}
	if config := v.Get("config"); config.Truthy() {
		p.Config = Bytes(config)
	}
	data, sizes := Bytes(v.Get("data")), Bytes(v.Get("sizes"))
	times, lengths, keys := Bytes(v.Get("times")), Bytes(v.Get("lengths")), Bytes(v.Get("keys"))
	for i := range len(sizes) / 4 {
		n := binary.LittleEndian.Uint32(sizes[4*i:])
		p.Data = append(p.Data, data[:n:n])
		data = data[n:]
		p.Times = append(p.Times, math.Float64frombits(binary.LittleEndian.Uint64(times[8*i:])))
		p.Lengths = append(p.Lengths, math.Float64frombits(binary.LittleEndian.Uint64(lengths[8*i:])))
		p.Keys = append(p.Keys, keys[i] != 0)
	}
	return p
}

// OpusHead is the OpusHead of Opus packets made of a sound of rate, which a
// browser may leave out; the delay is libopus's then.
func (p Packets) OpusHead(rate uint32) []byte {
	if len(p.Config) >= 19 {
		return p.Config
	}
	return opus.Head(1, 312, rate)
}

// Bytes copies a Uint8Array.
func Bytes(v js.Value) []byte {
	b := make([]byte, v.Length())
	js.CopyBytesToGo(b, v)
	return b
}
