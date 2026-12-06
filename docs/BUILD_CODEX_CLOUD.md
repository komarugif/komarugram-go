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

## Run tests and render the UI

Run these commands from the repository after sourcing `env.sh`.
`EGL_PLATFORM=surfaceless` lets the tests render without a display.

```bash
go vet -mod=readonly -p 4 ./internal/... ./cmd/... ./pkg/... ./assets
go vet -mod=readonly -p 4 gioui.org/app
mkdir -p /workspace/.komarugram-dev/mesa-cache
EGL_PLATFORM=surfaceless LIBGL_ALWAYS_SOFTWARE=1 \
  MESA_SHADER_CACHE_DIR=/workspace/.komarugram-dev/mesa-cache \
  go test -mod=readonly -p 4 -count=1 -short ./internal/... ./cmd/... ./pkg/... ./assets
```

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
