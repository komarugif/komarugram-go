// Copyright 2021 The Oto Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package oto

import (
	"errors"
	"fmt"
	"runtime"
	"syscall/js"
	"unsafe"

	"github.com/ebitengine/oto/v3/internal/mux"
)

type context struct {
	audioContext            js.Value
	scriptProcessor         js.Value
	scriptProcessorCallback js.Func
	err                     atomicError

	mux *mux.Mux
}

func newContext(sampleRate int, channelCount int, format mux.Format, bufferSizeInBytes int, _ string) (*context, chan struct{}, error) {
	ready := make(chan struct{})

	class := js.Global().Get("AudioContext")
	if !class.Truthy() {
		class = js.Global().Get("webkitAudioContext")
	}
	if !class.Truthy() {
		return nil, nil, errors.New("oto: AudioContext or webkitAudioContext was not found")
	}
	options := js.Global().Get("Object").New()
	options.Set("sampleRate", sampleRate)

	d := &context{
		audioContext: class.New(options),
		mux:          mux.New(sampleRate, channelCount, format),
	}

	if bufferSizeInBytes == 0 {
		// 4096 was not great at least on Safari 15.
		bufferSizeInBytes = 8192 * channelCount
	}

	buf32 := make([]float32, bufferSizeInBytes/4)

	// The click that started playback may already have reached the document.
	// Try immediately and retry on input if autoplay is still suspended.
	events := []string{"touchend", "keyup", "mouseup"}
	document := js.Global().Get("document")
	var onInput, onState js.Func
	connected, finished := false, false
	checkReady := func() {
		if finished || (d.err.Load() == nil && (!connected || d.audioContext.Get("state").String() != "running")) {
			return
		}
		finished = true
		for _, event := range events {
			document.Call("removeEventListener", event, onInput)
		}
		d.audioContext.Call("removeEventListener", "statechange", onState)
		onInput.Release()
		onState.Release()
		close(ready)
	}
	onState = js.FuncOf(func(js.Value, []js.Value) any {
		checkReady()
		return nil
	})
	onInput = js.FuncOf(func(js.Value, []js.Value) any {
		if d.audioContext.Get("state").String() == "suspended" {
			d.audioContext.Call("resume")
		}
		return nil
	})
	for _, event := range events {
		document.Call("addEventListener", event, onInput)
	}
	d.audioContext.Call("addEventListener", "statechange", onState)
	d.audioContext.Call("resume")

	if w := d.audioContext.Get("audioWorklet"); w.Truthy() {
		var onAddModuleSuccess, onAddModuleFailure js.Func
		onAddModuleFailure = js.FuncOf(func(this js.Value, arguments []js.Value) any {
			onAddModuleSuccess.Release()
			onAddModuleFailure.Release()
			d.err.Join(fmt.Errorf("oto: loading oto-worklet.js: %s", arguments[0].Call("toString").String()))
			checkReady()
			return nil
		})
		onAddModuleSuccess = js.FuncOf(func(this js.Value, arguments []js.Value) any {
			onAddModuleSuccess.Release()
			onAddModuleFailure.Release()
			node := js.Global().Get("AudioWorkletNode").New(d.audioContext, "oto-worklet-processor", map[string]any{
				"outputChannelCount": []any{channelCount},
				"processorOptions":   map[string]any{"bufferSize": len(buf32) / channelCount, "channelCount": channelCount},
			})
			port := node.Get("port")
			// When the worklet processor requests more data, send the request to the worklet.
			port.Set("onmessage", js.FuncOf(func(this js.Value, arguments []js.Value) any {
				d.mux.ReadFloat32s(buf32)
				buf := float32SliceToTypedArray(buf32)
				port.Call("postMessage", buf, map[string]any{
					"transfer": []any{buf.Get("buffer")},
				})
				return nil
			}))
			node.Call("connect", d.audioContext.Get("destination"))
			connected = true
			checkReady()
			return nil
		})
		w.Call("addModule", "oto-worklet.js").Call("then", onAddModuleSuccess, onAddModuleFailure)
	} else {
		// Use ScriptProcessorNode if AudioWorklet is not available.

		chBuf32 := make([][]float32, channelCount)
		for i := range chBuf32 {
			chBuf32[i] = make([]float32, len(buf32)/channelCount)
		}

		sp := d.audioContext.Call("createScriptProcessor", bufferSizeInBytes/4/channelCount, 0, channelCount)
		f := js.FuncOf(func(this js.Value, arguments []js.Value) any {
			d.mux.ReadFloat32s(buf32)
			for i := 0; i < channelCount; i++ {
				for j := range chBuf32[i] {
					chBuf32[i][j] = buf32[j*channelCount+i]
				}
			}

			buf := arguments[0].Get("outputBuffer")
			if buf.Get("copyToChannel").Truthy() {
				for i := 0; i < channelCount; i++ {
					buf.Call("copyToChannel", float32SliceToTypedArray(chBuf32[i]), i, 0)
				}
			} else {
				// copyToChannel is not defined on Safari 11.
				for i := 0; i < channelCount; i++ {
					buf.Call("getChannelData", i).Call("set", float32SliceToTypedArray(chBuf32[i]))
				}
			}
			return nil
		})
		sp.Call("addEventListener", "audioprocess", f)
		d.scriptProcessor = sp
		d.scriptProcessorCallback = f
		sp.Call("connect", d.audioContext.Get("destination"))
		connected = true
		checkReady()
	}

	return d, ready, nil
}

func (c *context) Suspend() error {
	c.audioContext.Call("suspend")
	return nil
}

func (c *context) Resume() error {
	c.audioContext.Call("resume")
	return nil
}

func (c *context) Err() error {
	return c.err.Load()
}

func float32SliceToTypedArray(s []float32) js.Value {
	bs := unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*4)
	a := js.Global().Get("Uint8Array").New(len(bs))
	js.CopyBytesToJS(a, bs)
	runtime.KeepAlive(s)
	buf := a.Get("buffer")
	return js.Global().Get("Float32Array").New(buf, a.Get("byteOffset"), a.Get("byteLength").Int()/4)
}

// NewWorklet connects a second processor from oto-worklet.js to the same
// output. The browser mixes its signal with the regular Oto players.
func (c *Context) NewWorklet(name string) js.Value {
	ctx := c.context.audioContext
	if !ctx.Get("audioWorklet").Truthy() {
		return js.Undefined()
	}
	node := js.Global().Get("AudioWorkletNode").New(ctx, name, map[string]any{
		"numberOfInputs": 0, "outputChannelCount": []any{2},
	})
	node.Call("connect", ctx.Get("destination"))
	return node
}
