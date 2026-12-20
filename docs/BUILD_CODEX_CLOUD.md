# KomaruGram Go in Codex Cloud

Use the prepared KomaruGram Go environment in Codex Cloud. If you are setting
up a new environment, select the repository, run the
`cloud-environment-onboarding:setup` skill, and publish the prepared environment
for future tasks.

The setup uses the existing checkout at `/workspace/komarugram-go` and places
Go, the Debian development libraries, the X11 tools, and the launcher scripts
under `/workspace/.komarugram-dev`. Each cloud task has its own checkout.
Reuse that checkout and read [AGENTS.md](../AGENTS.md) before editing.

## Build the Linux client

Source the environment file in each new shell before running Go commands.
Check that `go version` meets the version in [go.mod](../go.mod).

```bash
cd /workspace/komarugram-go
source /workspace/.komarugram-dev/env.sh
go version
mkdir -p /workspace/.komarugram-dev/bin
go build -mod=readonly -p 4 -o /workspace/.komarugram-dev/bin/messenger ./cmd/messenger
```

## Start the demo

After building, run this from a terminal in Cloud Desktop.

```bash
bash /workspace/.komarugram-dev/demo.sh
```

The launcher opens the sticker demo with mock data and a temporary profile.
No Telegram account is required. It uses Xephyr to work around the Cloud X11
server's shared-memory rendering issue. Check that the chat list and sticker
chat are visible, then close the Xephyr window when you are done. The same
launcher uses Xvfb when run from a shell without a desktop display.

In an older task workspace, the toolchain may be under
`/workspace/scratch/komarugram-env`. Source its `activate.sh` if the prepared
`env.sh` is missing. If Mesa reports `Failed to attach to x11 shm` when you
launch from the desktop, start Xephyr with `XEPHYR_NO_SHM=1` and point the
client at the nested display. The outer Xephyr window then avoids using
shared-memory images with the Cloud X11 server.

### Cloud tasks with `/workspace/.komaru/activate`

In this setup the shell and Cloud Desktop can have different `/tmp`
directories. Keep the executable and any launcher under `/workspace`
outside the checkout. The system `go` command may open the board game.
Build with the activated Go toolchain.

```bash
cd /workspace/komarugram-go
source /workspace/.komaru/activate
go build -mod=readonly -p 4 -o /workspace/.komaru/kg ./cmd/messenger
```

For a live check, run the following in a Cloud Desktop terminal. This
example uses the Debian packages `xserver-xephyr` and `libxcb-xv0` extracted
with `dpkg-deb -x` under `/workspace/.komaru/xephyr`. Install them there
if missing. Use a free display number. Without a window manager inside
Xephyr, a smaller screen can crop the composer and viewer buttons.

```bash
cd /workspace/komarugram-go
source /workspace/.komaru/activate
export LD_LIBRARY_PATH="$base/xephyr/usr/lib/x86_64-linux-gnu:$LD_LIBRARY_PATH"
XEPHYR_NO_SHM=1 "$base/xephyr/usr/bin/Xephyr" :87 -screen 1200x760 -nolisten tcp -noreset &
# Once Xephyr opens, run this from the same terminal.
DISPLAY=:87 "$base/kg" -demo -demo-quiet -demo-open inline
```

For Mini Apps, start a window manager **inside Xephyr** before running
the client. Otherwise the messenger can cover Chromium completely after
a preview, leaving no way to switch back and check the SDK response.
With Xfce installed, run `DISPLAY=:87 dbus-run-session -- xfwm4 --compositor=off &`
after Xephyr opens. The separate D-Bus session keeps the nested window
manager independent of the desktop. Try `@weather_bot app` in the demo,
choose **Share forecast**, cancel the preview, then minimize the messenger.
The Mini App should say **Message not sent**. **Choose group** should
restore the messenger and list only eligible groups.

Close the Xephyr window after the check. For headless tests source the
same activation script and use `EGL_PLATFORM=surfaceless`.

## Run tests and render the UI

Run these commands from the repository after sourcing `env.sh`.
`EGL_PLATFORM=surfaceless` lets the tests render without a display.

```bash
go vet -mod=readonly -p 4 ./internal/... ./cmd/... ./pkg/... ./assets
go vet -mod=readonly -p 4 gioui.org/app
mkdir -p /workspace/.komarugram-dev/mesa-cache
EGL_PLATFORM=surfaceless LIBGL_ALWAYS_SOFTWARE=1 \
  MESA_SHADER_CACHE_DIR=/workspace/.komarugram-dev/mesa-cache \
  go test -json -mod=readonly -p 4 -count=1 -short ./internal/... ./cmd/... ./pkg/... ./assets |
  go run -mod=readonly ./cmd/test-failures
```

`cmd/test-failures` prints each failed test with all it printed, and
keeps the whole run in a file it names (AGENTS.md, "Tests").

### Full test run

For the full suite, use FFmpeg, Chromium, Xvfb and `xauth`. VLC is needed
for the VLC integration tests. If the task lacks system packages, download
the Debian packages and their dependencies with APT and extract them with
`dpkg-deb -x` into a workspace directory. Put its `usr/bin` on `PATH` and
its `usr/lib/x86_64-linux-gnu` on `LD_LIBRARY_PATH`. Set `VLC_PLUGIN_PATH`
to `usr/lib/x86_64-linux-gnu/vlc/plugins` under the same directory.

- Download the three pinned WASM archives named in
  `internal/messenger/wasmmodule/module.go`. Verify the SHA-256 of each
  archive against the adjacent `SHA256` value before extracting it with
  `zstd -d`. Set `KOMARUGRAM_AVCDEC`, `KOMARUGRAM_AACDEC`, and
  `KOMARUGRAM_WALLET_WASM` to the corresponding absolute `.wasm` paths.
- Set `PLAYER_VIDEO` to an absolute path to a seekable video longer than
  20 seconds. This generates the fixture used in the Cloud run:

  ```bash
  export PLAYER_VIDEO=/workspace/komarugram-test-video.mp4
  ffmpeg -f lavfi -i 'testsrc2=size=480x270:rate=24' -t 25 -threads 2 \
    -c:v libx264 -preset ultrafast -pix_fmt yuv420p -g 24 \
    -b:v 1200k -minrate 1200k -maxrate 1200k -bufsize 2400k \
    -x264-params nal-hrd=cbr -movflags +faststart "$PLAYER_VIDEO"
  ```
- Run under `xvfb-run -a` so the Mini App tests can open browser windows.
  If Chromium exits immediately inside the Cloud command sandbox, run
  the test command outside that sandbox with the required approval.
  The system Chromium then works with its own sandbox enabled. Check
  the bridge first with `xvfb-run -a go test -count=1 -run '^TestBridge$' ./pkg/miniapp`.
- For headless VLC tests, use a test-only launcher that unsets `DISPLAY`,
  `WAYLAND_DISPLAY`, and the upper- and lower-case HTTP, HTTPS, and ALL
  proxy variables before invoking VLC. The integration fixtures serve video
  on loopback. Set `VLC_BINARY` to the absolute path of the real player and
  put this launcher on the test `PATH` as `vlc`:

  ```sh
  #!/bin/sh
  unset DISPLAY WAYLAND_DISPLAY
  unset http_proxy HTTP_PROXY https_proxy HTTPS_PROXY all_proxy ALL_PROXY
  exec "$VLC_BINARY" "$@"
  ```

For an additional Firefox ESR run, set `KOMARUGRAM_MINIAPP_BROWSER=firefox-esr`.
When Firefox's nested sandbox fails in the Cloud command sandbox, set
`MOZ_DISABLE_CONTENT_SANDBOX=1` and `MOZ_DISABLE_RDD_SANDBOX=1` for the
test browser process only. The bridge, single-load and profile-in-use tests
ran under Xvfb. The Firefox storage-mode test passed on a separate retry
with `MOZ_HEADLESS=1` and `dbus-run-session`.

With those paths set, use writable cache, config and runtime directories
under the workspace. Run the package suite without `-short`, then run the
render suite separately. Avoid starting several cold Go builds at once.
The generated gotd package can use several gigabytes per compiler process.
On a four-core instance, overlapping a cross-build and the render suite
with the tests caused the video message and GIF tests to miss their frame
deadlines. If that happens, let the other jobs finish, run the affected
packages with `-p 1` and rerun `go run ./cmd/render-all -only '^audio$'`
in a separate output directory. The render command clears existing PNGs
in its output directory.

```bash
test_dir=$(mktemp -d /workspace/komarugram-tests.XXXXXX)
export XDG_CACHE_HOME="$test_dir/cache"
export XDG_CONFIG_HOME="$test_dir/config"
export XDG_RUNTIME_DIR="$test_dir/runtime"
export MESA_SHADER_CACHE_DIR="$XDG_CACHE_HOME"
mkdir -p "$XDG_CACHE_HOME" "$XDG_CONFIG_HOME" "$XDG_RUNTIME_DIR"
chmod 700 "$XDG_RUNTIME_DIR"
export EGL_PLATFORM=surfaceless LIBGL_ALWAYS_SOFTWARE=1
unset KOMARUGRAM_FONT_EMOJI
xvfb-run -a -s '-screen 0 1280x900x24' \
  go test -json -mod=readonly -p 2 -count=1 -timeout=20m ./... |
  go run -mod=readonly ./cmd/test-failures
GOFLAGS='-mod=readonly -p=2' xvfb-run -a -s '-screen 0 1280x900x24' \
  go run ./cmd/render-all /workspace/komarugram-renders
```

Run the extra emoji-font check separately. Exporting the override for
the whole suite changes the defaults that `internal/messenger/fonts`
checks.

```bash
KOMARUGRAM_FONT_EMOJI=/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf \
  go test -count=1 -run '^TestAdvancesOfSpacesAfterSymbolsDoNotDependOnTheWidth$' \
  ./internal/messenger/styledtext
```

Live Telegram and hardware TPM tests require an authorized account or a
TPM device and have their own opt-in environment variables.

The Cloud run also exercised the video checks with temporary links to the
generated fixture at `video.mp4` and under `videos/`, the emoji-list check
with Telegram Desktop's matching `emoji.txt` and sprite files, and the
emoji-font check with `KOMARUGRAM_FONT_EMOJI` pointing to Noto Color Emoji.
The storage probe used `STORAGE_PROBE=1`. The MSIX source-generation test
used `MSIX_PRI_DIR` pointing to a scratch directory.

The media viewer's text-edit render originally failed with
`eglMakeCurrent error 0x3008`. Its final screenshot now uses the same
serialized headless renderer as text rendering, so releasing an EGL
context during text rendering cannot invalidate the screenshot's context.

### Single composer render

To save a composer preview, run the existing render test with `COMPOSER_PNG`.

```bash
render_dir=$(mktemp -d /workspace/komarugram-renders.XXXXXX)
EGL_PLATFORM=surfaceless LIBGL_ALWAYS_SOFTWARE=1 \
  MESA_SHADER_CACHE_DIR=/workspace/.komarugram-dev/mesa-cache \
  COMPOSER_PNG="$render_dir/composer.png" \
  go test -mod=readonly -count=1 -run '^TestRenderComposer$' ./internal/messenger/ui
printf '%s\n' "$render_dir/composer.png"
```

Open the PNG to inspect the result. See [UI components](UI_COMPONENTS.md) for
other render variants and [AGENTS.md](../AGENTS.md#tests) for the project's test
workflow.
