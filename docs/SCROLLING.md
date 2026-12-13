# Scrolling: a wheel, a touchpad and a trackpoint

How far and how a list scrolls for each device, measured live against
Chrome, the reference; and how it was measured, to measure again.

## The reference: Chromium

Lists scroll as Chrome does, in a window of Wayland and one of XWayland
alike. Chrome was chosen by measurement: it scrolls the same in both
windows (a notch is 120 Dp and the same curve in either), it is the
nearest to the project of the programs at hand, and its scrolling is
written down in its sources. Telegram Desktop was not installed on the
machine of the measurements; Firefox was not measured (a fresh profile
asks to accept its terms of use first).

- **A wheel's notch** scrolls 120 Dp, over Chromium's curve
  (`third_party/gio-mw/widget/scroll/wheel.go`, a port of
  `cc/animation/scroll_offset_animation_curve.cc`): ease-in-out
  `cubic-bezier(0.42, 0, 0.58, 1)` over 200 ms for 120 Dp or less, 100 ms
  for 480 Dp or more, linearly between. A notch that comes while the list
  scrolls moves the target on by 120 Dp and starts a segment that keeps
  the list's velocity: its first control point's slope is the velocity,
  and it lasts no longer than 2.5 times the time the velocity takes to
  cover what is left. A high-resolution wheel's fractions of a notch
  scroll their fractions.
- **A touchpad** scrolls 12 pixels for each unit of Wayland's axis values,
  at once, with a fling after it on Wayland. Under XWayland a touchpad
  cannot be told from a wheel: XWayland makes a notch of 10 units, Gio on
  X11 sends a notch as 120, and the list glides by it as by a wheel's
  fractions, as Chrome does there, without a fling.
- **A trackpoint** (`continuous`) scrolls as a touchpad, without a fling:
  it stops when the stick is let go.

Gio sends a notch as 120 on X11 and Wayland (the fork, `LOCAL_CHANGES.md`
there: `wl_seat` 8 and `axis_value120`), as on Windows; a list multiplies
it by the window's `PxPerDp` (`scroll.Distance`), as Chrome scrolls Dp.

## Measurements

KDE Plasma 6 on Wayland, KWin, in a VM (VirtualBox, no 3D: the client
draws with llvmpipe), one output of 1920×953 at a scale of 1, 2026-12-13.
Chrome 159 with a profile of its own, `--ozone-platform=wayland` and
`=x11`; the demo client (`-demo -demo-quiet -demo-open sticker`, the
history of a chat), natively and with `env -u WAYLAND_DISPLAY`.

Times are milliseconds after the first event; a curve's 50 % and 100 %
are when the list had moved half and all of its way. The client's frames
come every 35 to 50 ms in the VM (Chrome's every 17): its curve is
sampled more sparsely, and is compared with Chromium's curve at its
frames' times ("from the curve"), given the times its events came.

### A wheel's notch

| Program | Window | Notch | 50 % | 100 % | From the curve |
|---|---|---|---|---|---|
| Chrome | Wayland | 120 px | 109 | 214 | ≤ 1.6 px |
| Chrome | XWayland | 120 px | 101 | 201 | ≤ 1.6 px |
| Client, before | Wayland | 150 px | 42 | 203 | Material's ease-out |
| Client, before | XWayland | 100 px | 64 | 235 | Material's ease-out |
| Client | Wayland | 120 px | 103 | 209 | ≤ 0.8 px |
| Client | XWayland | 120 px | 101 | 232 | ≤ 1.0 px |

Before, the notch was the compositor's axis value × 10 on Wayland (KWin
sends 15 with a notch) and 20 × 5 on X11, and glided over Material's
`EasingStandard`, which moves most at the start.

### Five notches 30 ms apart

| Program | Window | Distance | 100 % | From the curve |
|---|---|---|---|---|
| Chrome | Wayland | 598 px | 254 (122 after the last) | ≤ 9 px |
| Chrome | XWayland | 598 px | 242 (118 after the last) | ≤ 17 px |
| Client, before | Wayland | 750 px | 374; still until 193 | — |
| Client, before | XWayland | 500 px | 305; still until 120 | — |
| Client | Wayland | 600 px | 247 | ≤ 10.5 px |
| Client | XWayland | 600 px | 244 | ≤ 4.4 px |

Before, each notch started the animation over from its beginning, with
what was left of it: the list stood still while notches came faster than
its frames, then jumped (473 px in one frame on Wayland). Chrome's own
distance from its curve is that of the events' time stamps, which reach
its compositor a little later; the client's, of the frames its events
wait for.

### A high-resolution wheel: four quarters of a notch

| Program | Window | Distance |
|---|---|---|
| Chrome | Wayland | 120 px, as four of 30 |
| Client, before | Wayland | 70 px: KWin sent `wl_seat` 5 one step with an axis value of 7 |
| Client | Wayland | 120 px, as four of 30 |
| Client | XWayland | 120 px, as four of 30 |

### A touchpad: two fingers 20 mm down over 200 ms

KWin sent 25 axis values of 8.414.

| Program | Window | A value | During the swipe | In all | Fling |
|---|---|---|---|---|---|
| Chrome | Wayland | 101 px | 2120 px | 4532 px, by 2.0 s | yes |
| Chrome | XWayland | 100 px | 2196 px | 2196 px, glides to 298 ms | no |
| Client, before | Wayland | 21 px | 526 px | 1026 px, by 1.8 s | yes |
| Client, before | XWayland | 84 px | | 1851 px, glides to 403 ms | no |
| Client | Wayland | 101 px | 2322 px | 5190 px, by 1.5 s | yes |
| Client | XWayland | 101 px | | 2341 px, glides to 323 ms | no |

Gio's fling (`gioui.org/internal/fling`) goes 19 % further than Chrome's
and stops sooner; it was left as it is.

### A trackpoint: 40 counts of 3 at 10 ms, the middle button held

KWin sent 25 axis values of 3, source `continuous`.

| Program | Window | A value | In all |
|---|---|---|---|
| Chrome | Wayland | 36 px | 900 px, stops with the stick |
| Chrome | XWayland | 36 px | 863 px |
| Client, before | Wayland | 15 px | 655 px, with a fling to 1.5 s |
| Client, before | XWayland | 30 px | 750 px |
| Client | Wayland | 36 px | 900 px, stops with the stick |
| Client | XWayland | 36 px | 864 px |

### Not measured

- A scale other than 1: the VM's KWin could not be nested at a scale of
  2 (no buffers without 3D), and the session's display was not changed.
  The code scales a notch by `PxPerDp` and a touchpad on Wayland by the
  buffer's scale; `TestWheelDuration` checks the curve's durations in Dp.
- Native X11: the touchpad's scale there (`TouchpadScale` 1, a unit of
  XInput 2 as a notch, as Chrome does under XWayland) is derived, not
  measured.
- A real mouse, touchpad and trackpoint: the devices were made through
  uinput, a wheel with `REL_WHEEL` and `REL_WHEEL_HI_RES` as the kernel
  makes them for a mouse, which libinput and KWin take as a mouse's.
- Windows, macOS and Haiku: unchanged but for Haiku's notch, 120 instead
  of 100, not checked there.

## How to measure

- **Chrome**: a page that logs `wheel` (`deltaY`, `deltaMode`,
  `timeStamp`) and the scrolling element's `scrollTop` at each
  `requestAnimationFrame`, served by a local server that writes what the
  page posts to a file. Start Chrome with `--user-data-dir` in a scratch
  directory and `--ozone-platform=wayland` or `=x11`.
- **The client**: `-scroll-log FILE` writes each scroll event a list
  receives (`E`: the event, the distance, the window's scale) and each
  frame a list moves in (`F`: the frame's time and the pixels it moved
  by), whose sum is the curve. Run the demo with
  `-demo-settings` setting `"motion_mode": 1`, or the demo may follow a
  system that turns animations off.
- **Input**: devices made through `/dev/uinput` (`cmd/uinput-pointer`
  for a mouse; a clickpad with two slots and `INPUT_PROP_BUTTONPAD`, and a
  pointing stick with `INPUT_PROP_POINTING_STICK`, for the others).
  `WAYLAND_DEBUG=client` shows what the compositor sends;
  `GIO_X11_XI2_TRACE=1`, what XInput 2 does.

## What other toolkits do on Wayland

Read from their sources, not measured. Pixels for each unit of a
`wl_pointer.axis` value, in logical pixels:

| Program | Touchpad (`finger`) | Trackpoint (`continuous`) | Kinetic scrolling after a trackpoint |
|---|---|---|---|
| Chrome (measured) | ×12 | ×12 | no |
| GTK 4 | ×2.5 | ×2.5, the same | yes |
| GTK 3 | ×min(page^(2/3), page/2) / 10: ×7.1 for a list 600 px high, ×8.6 at 800, ×10 at 1000 | the same | yes |
| Qt Widgets | ×0.3 × the step of a line: ×6 at a 20 px step | the same | no |
| Telegram Desktop | ×2.5 × its interface scale | the same | no |
| KomaruGram | ×12 | ×12 | no |

- GTK 4 (`gdk/wayland/gdkseat-wayland.c`, `gtk/gtkscrolledwindow.c`):
  surface units × `MAGIC_SCROLL_FACTOR` 2.5, a wheel's notch
  `pow(page_size, 2/3)`; kinetic scrolling after a stop, for a trackpoint
  too.
- GTK 3 (`gdk/wayland/gdkdevice-wayland.c`): axis values / 10, then
  `MIN(pow(page_size, 2/3), page_size/2)`. Firefox and the programs of
  XFCE and MATE are GTK 3.
- Qt (`qwaylandinputdevice.cpp`, `qabstractslider.cpp`): `angleDelta` of
  120 a notch; Qt Widgets scroll 3 lines a notch, without kinetic
  scrolling.
- Telegram Desktop (`lib_ui/ui/ui_utility.cpp`, `ScrollDeltaF`):
  `pixelDelta × 2.5` where the device has `PixelScroll`, otherwise
  `angleDelta`; no kinetic scrolling.

The touchpad is where these differ most: GTK 4 and Telegram Desktop
scroll a touchpad nearly five times slower than Chrome. KomaruGram
follows Chrome there too: a touchpad under XWayland comes as a wheel's
fractions, which scroll as Chrome's, and a window of Wayland must scroll
as far as one of XWayland.
