# The messenger on Android

At its start: the APKs build, and what works in them is still to be
found out. The same `cmd/messenger`, as a library in an app that Gio
makes, laid out in one column where the window is narrow
([UI_COMPONENTS.md](UI_COMPONENTS.md), "One column").

## The build on GitHub

`.github/workflows/android.yml` builds two APKs with
[gogio](https://gioui.org/doc/install/android) at each push to
`android-port` that changes more than documents. GitHub's machine has the
Android SDK, the NDK and Java; nothing is installed here.

| Artifact | For |
|---|---|
| `KomaruGram-arm64` | phones and tablets |
| `KomaruGram-amd64` | Waydroid and emulators on a PC |

Take them from the repository's **Actions** tab: the newest run of
"Android", "Artifacts" at its end; GitHub asks to sign in. Or, with `gh`:

```sh
gh run download -R komarugif/komarugram-go -n KomaruGram-amd64 -D <directory> [run id]
```

They are kept for 14 days. A failed run shows the step that failed; the
compiler's messages are at its end (`gh run view --log-failed`).
The first build takes longest; later ones take what did not change from
GitHub's cache. The button "Run workflow" shows only once the
file is on the main branch.

Install one with `adb install <apk>`, or `waydroid app install <apk>`.

**An APK does not install over the one of another run.** Each run signs
with a key of its own, as no key is kept yet: uninstall the app first,
and its sign-ins and history go with it.

## The build on one's own machine

It needs about 5 GB: Java 17, and an Android SDK with a platform,
build-tools and the NDK, named by `ANDROID_HOME`. Then run what the step
"Build" of the workflow runs.

## What is known to be missing

From reading the code, not from running it:

- **Decoders in the sandbox are slow.** wazero 1.12 compiles on Linux and
  not on Android, where it interprets (`compilerPlatformSupports`).
- **No hardware decoder of videos.** It is the client started again as a
  process of its own, which an Android app cannot do (`pkg/hwvideo`).
- **Choosing and saving files** starts `kdialog` or `zenity`.
- **Notifications** show nothing (`internal/notify`).
- **The microphone, the camera, Mini Apps and opening links** start
  programs of a desktop.
- **The icon's whiskers are cut.** gogio gives the whole picture as an
  adaptive icon, of which Android shows the middle two thirds.
