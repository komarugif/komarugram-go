// SPDX-License-Identifier: Unlicense OR MIT

package voice

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The microphone of a call is read by WASAPI, as a stream for communications:
// Windows then takes the device chosen for calls, turns other sounds down, and
// cancels the echo and the noise where the device's driver can.

func init() { live = listenWASAPI }

var (
	clsidDeviceEnumerator = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidDeviceEnumerator   = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidAudioClient2       = windows.GUID{Data1: 0x726778cd, Data2: 0xf60a, Data3: 0x4eda, Data4: [8]byte{0x82, 0xde, 0xe4, 0x76, 0x10, 0xcd, 0x78, 0xaa}}
	iidCaptureClient      = windows.GUID{Data1: 0xc8adbd64, Data2: 0xe71e, Data3: 0x48a0, Data4: [8]byte{0xa4, 0xde, 0x18, 0x5c, 0x39, 0x5c, 0xd3, 0x17}}

	coCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
)

// The places of the methods called in their interfaces' tables.
const (
	unknownRelease = 2

	enumeratorDefault = 4 // IMMDeviceEnumerator::GetDefaultAudioEndpoint
	deviceActivate    = 3

	clientInitialize    = 3
	clientStart         = 10
	clientStop          = 11
	clientSetEvent      = 13
	clientGetService    = 14
	clientSetProperties = 16 // IAudioClient2

	captureGetBuffer     = 3
	captureReleaseBuffer = 4
	captureNextPacket    = 5
)

// object is a COM object: a pointer to its table of methods.
type object struct{ table *[32]uintptr }

func (o *object) call(method int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.table[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	runtime.KeepAlive(args)
	return uint32(r)
}

// wasapiError is what a failed call of Windows' tells.
func wasapiError(what string, result uint32) error {
	err := ErrMic
	switch result {
	case 0x80070005: // E_ACCESSDENIED: the settings of Windows forbid it
		err = ErrAccess
	case 0x8889000a: // AUDCLNT_E_DEVICE_IN_USE
		err = ErrBusy
	}
	return fmt.Errorf("%w: %s: %#x", err, what, result)
}

func listenWASAPI(ctx context.Context, take func([]int16)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		return err
	}
	defer windows.CoUninitialize()

	const all = 23 // CLSCTX_ALL
	var enumerator, device, client, capture *object
	failed := func(result uint32) bool { return int32(result) < 0 }
	release := func(o **object) {
		if *o != nil {
			(*o).call(unknownRelease)
		}
	}
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidDeviceEnumerator)), 0, all, uintptr(unsafe.Pointer(&iidDeviceEnumerator)), uintptr(unsafe.Pointer(&enumerator)))
	if failed(uint32(r)) {
		return wasapiError("the list of devices", uint32(r))
	}
	defer release(&enumerator)
	const capturing, communications = 1, 2
	if r := enumerator.call(enumeratorDefault, capturing, communications, uintptr(unsafe.Pointer(&device))); failed(r) {
		return wasapiError("the default microphone", r)
	}
	defer release(&device)
	if r := device.call(deviceActivate, uintptr(unsafe.Pointer(&iidAudioClient2)), all, 0, uintptr(unsafe.Pointer(&client))); failed(r) {
		return wasapiError("the microphone", r)
	}
	defer release(&client)
	properties := struct{ size, offload, category, options int32 }{size: 16, category: 3} // AudioCategory_Communications
	// Without it the sound is only not cleaned.
	client.call(clientSetProperties, uintptr(unsafe.Pointer(&properties)))

	// WAVEFORMATEX: Windows converts from what the device gives.
	format := struct {
		tag, channels    uint16
		rate, bytes      uint32
		align, bits, end uint16
	}{1, 1, Rate, Rate * 2, 2, 16, 0}
	const (
		shared  = 0
		convert = 0x80000000 | 0x08000000 // AUTOCONVERTPCM, SRC_DEFAULT_QUALITY
		onEvent = 0x00040000              // EVENTCALLBACK
		buffer  = 40 * 10_000             // 40 ms, in 100 ns
	)
	arguments := []uintptr{shared, convert | onEvent}
	for _, long := range []int64{buffer, 0} {
		arguments = append(arguments, uintptr(long))
		if unsafe.Sizeof(uintptr(0)) == 4 {
			arguments = append(arguments, uintptr(long>>32))
		}
	}
	if r := client.call(clientInitialize, append(arguments, uintptr(unsafe.Pointer(&format)), 0)...); failed(r) {
		return wasapiError("the microphone's stream", r)
	}
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	if r := client.call(clientSetEvent, uintptr(event)); failed(r) {
		return wasapiError("the microphone's event", r)
	}
	if r := client.call(clientGetService, uintptr(unsafe.Pointer(&iidCaptureClient)), uintptr(unsafe.Pointer(&capture))); failed(r) {
		return wasapiError("the microphone's samples", r)
	}
	defer release(&capture)
	if r := client.call(clientStart); failed(r) {
		return wasapiError("starting the microphone", r)
	}
	defer client.call(clientStop)

	pcm := make([]int16, Rate/10)
	for ctx.Err() == nil {
		if _, err := windows.WaitForSingleObject(event, 100); err != nil {
			return err
		}
		for {
			var frames, flags uint32
			if r := capture.call(captureNextPacket, uintptr(unsafe.Pointer(&frames))); failed(r) {
				return wasapiError("the microphone", r) // unplugged, among others
			}
			if frames == 0 {
				break
			}
			var data *int16
			if r := capture.call(captureGetBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0); failed(r) {
				return wasapiError("the microphone", r)
			}
			if int(frames) > len(pcm) {
				pcm = make([]int16, frames)
			}
			part := pcm[:frames]
			const silent = 2 // AUDCLNT_BUFFERFLAGS_SILENT
			if flags&silent != 0 || data == nil {
				clear(part)
			} else {
				copy(part, unsafe.Slice(data, frames))
			}
			capture.call(captureReleaseBuffer, uintptr(frames))
			take(part)
		}
	}
	return ctx.Err()
}
