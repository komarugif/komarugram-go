# Recording video messages

Click the microphone or camera to switch modes. Hold for half a second to
start. Moving off the button or losing window focus cancels a hold.
Right-click opens a menu that switches modes too. The global preference is
`round_video`. A chat allowing only one type temporarily selects it.

Send finishes the MP4 and hands it to the outbox. Escape and the cross
discard it. At one minute the camera stops and the composer offers
playback, Send and Discard. Changing chats or closing the window discards
an unsubmitted recording.

## Capture

Use FFmpeg with libx264, AAC, the platform's input devices and ffprobe.
The external integrations setting accepts a custom FFmpeg path. On macOS
the client also searches the standard Homebrew paths when launched from
Finder. The app bundle needs usage descriptions for both camera and
microphone. For a local demo bundle, run from the project root on macOS:

```sh
bundle="$(mktemp -d)/KomaruGram.app"
mkdir -p "$bundle/Contents/MacOS"
cp -R assets/macos/. "$bundle/Contents/"
go build -o "$bundle/Contents/MacOS/messenger" ./cmd/messenger
open "$bundle" --args -demo -demo-quiet -demo-open 2
```

The system controls device access. A refusal can be changed in System
Settings under Privacy & Security. A terminal launch may use the terminal's
permissions. The application does not open a camera for a mode change.

The capture inputs are AVFoundation on macOS, DirectShow on Windows and
V4L2 with PulseAudio or ALSA on Linux. Haiku's FFmpeg lacks a camera
input. Its Media Kit voice helper only provides sound.

Android records with its own camera and codecs, with no FFmpeg:
[BUILD_ANDROID.md](BUILD_ANDROID.md), "Recording". The rest of this section
is of FFmpeg.

The encoder crops the center to a square and mirrors it, following
Telegram Desktop's `ui/controls/round_video_recorder.cpp`. One process
produces the 400 × 400 H.264/AAC recording and the 15 fps preview. The
preview queue holds one frame. Switching cameras closes the current MP4
segment before opening the next device, so the change can cause a brief
gap. The final file uses fast start and has no circular mask.

## Checks without a camera or a Telegram account

```sh
go test ./pkg/roundvideo
go test ./internal/messenger/ui -run 'TestRecordGesture|TestRoundCaptureLifecycle|TestClickCancelsUpload'
go test ./internal/messenger/tgstore -run TestOutgoingRound
go run ./cmd/render-all -only 'composer-round-|composer-voice'
```

The FFmpeg integration tests use generated pictures and sound. They
exercise camera switching, cancellation and the time limit. UI tests
substitute a capture function and step the Gio clock. The transport test
removes the original once staged and checks the uploaded document, its
thumbnail, reply and topic.
