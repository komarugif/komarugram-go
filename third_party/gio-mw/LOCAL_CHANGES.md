# Local gio-mw changes

Base: [gio-mw](https://git.sr.ht/~schnwalter/gio-mw) at `be0445f`
("add update instructions", 2026-02-21), the pseudo-version
`v0.0.0-20260221053317-be0445f63b48` that the root go.mod still names; the
root go.mod selects this copy with a `replace`.

The fork came into the repository with its changes already made, and they
were not written down then. This list was made on 2026-10-13 by comparing
the copy with that commit; later changes are added as they are made.

To compare again: clone the repository, check out `be0445f`, replace
`git.sr.ht/~schnwalter/gio-mw` with `gio-mw` in its Go files, and
`diff -r` it with this directory.

## Module

- The module is `gio-mw`, not `git.sr.ht/~schnwalter/gio-mw`: every import,
  `go.mod` and the README's update command. Most files that differ from the
  base differ only in this (`defaults/schemes`, `cmd/genscheme`, the themes
  of the widgets, most examples).
- `examples/kitchen/go.mod` carves the kitchen out of the module, so that
  `gio-mw/examples/kitchen` is not ambiguous. The messenger's kitchen is
  `internal/kitchen`, built on it.
- `internal/examples` and `internal/router` moved to `exp/examples` and
  `exp/router`, for the kitchen outside the module to import them.
- `github.com/godbus/dbus/v5` is required, by `exp/appearance` and
  `exp/powersave`.

## Motion

- The frame can disable individual animation kinds. Overlay visibility,
  press ripples, loading indicators, progress interpolation, scrollbar
  appearance and smooth list scrolling each follow their own kind.
  Checkbox and slider transitions share a kind.

Upstream animated only an indicator's progress (with the easing functions
of `wdk/easing.go`, still there); widgets here
animate as Material 3 describes, and every animation can be turned off.

- `token/motion.go`: `Easing`, a cubic Bézier like CSS `cubic-bezier()`,
  with `Ease` and its derivative `Slope`, and the Material 3 easing tokens (`EasingStandard`,
  `EasingEmphasizedDecelerate`…). `token/motion_test.go`.
- `token/color.go`: `LerpColor` mixes two colors with premultiplied alpha,
  so a fade to or from transparent keeps the visible color's hue.
- `wdk/animation.go`: `FloatTween` and `ColorTween` animate a value towards
  a target given every frame, from wherever it is when the target changes.
  The zero value starts at the first target; without a clock (`gtx.Now`
  zero, as in tests) or with animations off they jump to the target.
  A target given while the value moves is timed from the frame before,
  with the standard decelerate easing (unless one is set): timed from its
  own frame, the value stood in place in every frame with a new target, so
  progress given every frame never moved a bar until it stopped coming
  (2026-10-22: 0% all the way to a target of 100% in 40 frames); with the
  standard easing, which starts at rest, it moved but kept up to 40% behind.
  Now it keeps about two frames behind. `wdk/animation_test.go`
  (`TestFloatTweenFollowsMovingTarget`).
- `wdk/motion.go`: `SetAnimationsEnabled` / `AnimationsEnabled` turn
  animations off for a frame through `gtx.Values`. The messenger sets it
  every frame from `internal/motion` (the user's choice, power saving).
  `AnimationKind` names the kinds the messenger's settings turn off one by one;
  its bits are kept in them, so new kinds go last.
- `wdk/ripple.go`: `Ripple`, the press ripple of Compose's Material 3
  (expands in 225 ms, fades in 75 ms and out 150 ms after the release),
  drawn from the presses of a `widget.Clickable`'s `History`. It replaces
  the pressed state layer, which widgets draw only when `RipplesEnabled` is
  false. `Clip` is a function, called only while a ripple is visible: a
  shape made for every widget in every frame made most of the operations of
  a list's row (330 of 382 bytes; 14% of a frame of the chat list).
  `wdk/ripple_test.go`. The messenger's `surface` draws it too.
- `wdk/shaped.go`: `CornerShapes.Resolve` turns corners adapted to the size
  into sizes, and `LerpCornerShapes` interpolates two shapes, for shapes
  that morph (a pressed button).
- `wdk/elevation.go`: `DrawShadow` and `ShadowSize` take the shadow apart
  from `Elevation`, for a shadow between two levels.
- Widgets: each keeps its tweens in an `animation` struct, one per widget,
  or per option for `checkbox`, `radio` and `toggle` (a map by value, kept
  as long as the clickables are).
  - `button`: the container's shape morphs to the pressed one; shadow,
    container, outline, state layer, label and icon colors animate; ripple.
  - `checkbox`: the check mark is drawn along its length and morphs into the
    dash of the indeterminate state; the outline fades as the container
    fills; ripple. The whole row, label included, is clickable.
  - `radio`: the dot grows from the center; ripple; the whole row is
    clickable.
  - `toggle`: the handle slides and changes size, the check icon fades, the
    state layer follows the handle; ripple. The row is drawn outside the
    clickable, whose clip cut the state layer; the clickable lies under all
    of the row, label included, as a checkbox's does (`TestLabelClickToggles`).
    `LayoutWithLabel` can put a custom label with an icon in the same row.
  - `rail`: the colors of the indicator, the label and the state layer
    animate; ripple. `rail_theme.go` adds
    the hover and press opacities of an item's state layer.
  - `tab`: the active indicator slides between tabs in one row and grows
    from the center when they wrap; label colors animate; ripple. The widths
    of the tabs are kept in the `Group`, cleared every frame, not a map made
    every frame.
  - `input`: the label floats up and scales between its resting and its
    floating place; the caret appears once the label is out of its way
    (`wdk.EditorStyle.HideCaret` hides the caret of an empty editor).
  - `overlay`: items animate in and out (side items slide from their edge,
    centered ones grow and fade, top and bottom ones slide a little and
    fade); `ClearItem` closes an item, which is removed once it has animated
    out (at once with animations off). `CloseOnScrim` and `Closed` are new.
    The top item is the last one not closing.
  - `indicator`: progress animates with a `FloatTween`; a linear one
    spans its whole width, as Material 3's: upstream put `EnabledSpacing`,
    the gap between the active indicator and the track, at both ends too,
    and took the gap itself from a constant of its own rather than the
    theme. It ends without Material 3's stop indicator, the dot at the end
    of the track, by the maintainer's choice (2026-10-22): its thickness is
    0 by default, which draws none, and a theme can give it one;
    `CircularIndeterminate` (`indeterminate.go`) is the rotating spinner,
    where upstream had a TODO. `indeterminate_test.go`.
  - `slider`: the handle slides between the stops (a `FloatTween` of the
    stop's index, fractional on the way, which the tracks, the stops and the
    handle are drawn from) instead of jumping, whether a drag, a click or
    `SetValue` moved it; the handle narrows and widens as it is pressed and
    released. It moves in 100 ms, fast at the start (emphasized
    decelerate), as a slider is dragged and clicked. `slider_test.go`.

## Surfaces

- `exp/surface_theme.go`, `exp/surface_variants.go`: the stack of surface
  themes lives in `gtx.Values` (`SurfaceNamespace`), one per window and
  frame; upstream it was one for the whole program, which windows drawn
  from their own goroutines pushed and popped at once. `GetSurfaceTheme`
  and `NewSurfaceTheme` take `gtx`, the background surface resets the stack
  if a frame draws it twice, and with an empty stack `GetSurfaceTheme`
  returns the material theme's background instead of panicking.
  `exp/surface_theme_test.go`.

## Text and icons

- `defaults/fonts.go`, `defaults/theme.go`: `SetFonts` gives every theme
  made after it the program's own fonts (the user's font files, the emoji
  font, emoji drawn as pictures by `text.EmojiImages`, a Gio fork change),
  tried before the system's families. With an emoji font of its own the
  families no longer name Noto Color Emoji, whose digits would otherwise be
  drawn for all text on a system without the text fonts named before it.
  On Android, which has none of those, the families name its own Source
  Sans Pro and Roboto instead.
  `SubscribeFonts` tells the windows of a change that comes on its own, as
  a font fetched in a browser.
- `wdk/require.go`: `RequireIconWidget` keeps the four colors and sizes an
  icon was drawn in last, each in its own `widget.Icon`, which keeps only
  the picture of the last one: an icon drawn in two colors in a frame (the
  kind of a chat, in the selected row and the others) was rasterized again
  twice a frame. Safe for several windows. `wdk/require_test.go`.
- `widget/search`: the hint stays until something is typed, focused or
  not, and the editor is centered on the hint's line.
- `widget/checkbox`, `widget/toggle`, `widget/radio`: the function told of
  a change may be nil; a click on one made without it panicked
  (`checkbox_test.go`).
- `widget/toggle`: expose `Update` so screens can process clicks before
  laying out dependent controls. Layout still consumes input on its own.
- `widget/radio`: `LayoutWithDescriptions` takes optional supporting text
  per option. It wraps under the title, belongs to the same click target
  and is the radio button's accessibility description. The circle lines
  up with the first line of the title for either position of the icon.

## New packages

- `exp/appearance`: watches the system's light or dark scheme (Linux: the
  XDG desktop portal, GNOME, XFCE's and GNOME's theme names over D-Bus;
  Windows and macOS: polled, browsers: prefers-color-scheme changes,
  Android: the Gio fork's `app.WatchNightMode`). `appearance_test.go`.
  `Fixed` reports one scheme and watches nothing, for a window no system
  shows, as tests and renders draw.
  It watches the system's accent color too (`Accent`): on KDE Plasma the
  selection color of kdeglobals, which Plasma makes from the accent (else
  its `AccentColor`), read again on KConfig's `ConfigChanged` and the
  portal's change, and 300 ms after the last of them: the signals come
  about when the file is replaced, some before it, and Plasma's portal,
  which reads it then, tells of a new accent with the one before it;
  elsewhere on Linux the portal's `accent-color` (GNOME
  47); on Windows the DWM `AccentColor` (on Windows 7, which has none,
  the glass's color as DWM draws it now, `DwmGetColorizationColor`, and
  `ColorizationColor` where DWM does not tell: the color the
  personalization previews is in the registry only once it is saved),
  polled; none elsewhere. `WithAccent`
  gives a `Fixed` monitor one.
  `appearance_linux_test.go`.
- `defaults/schemes`: `SchemeFromSeed` makes the Material 3 scheme of a
  seed color, light or dark, as the Material Theme Builder made Baseline
  (the "tonal spot" variant), in HCT (`hct.go`: CAM16 and its inverse,
  written from the published equations, with tone as CIE L*). Baseline's
  seed gives Baseline within two steps of a channel (`seed_test.go`).
  `SchemeFromSeedNeutral` is the same scheme with gray surfaces, background
  and outlines (the neutral palettes without chroma), and `BaselineSeed`
  is Baseline's seed. A chroma of zero is an exact sRGB gray, as in
  Material's own solver: CAM16's gray is a shade warm.
- `exp/animation`: the kinds of animations a user may turn off, which
  `wdk.AnimationKind` is an alias of. It imports nothing of Gio, for a
  program without windows to keep the setting.
- `exp/powersave`: watches power saving, the battery and the system's
  animation setting (Linux: power-profiles-daemon, UPower, the portal's
  GNOME and KDE settings over D-Bus; Windows: polled), with the `Policy`
  of the Auto, On and Off modes. `powersave_test.go`.
- `widget/scroll`: a list with smooth wheel scrolling, kinetic scrolling
  after a touchpad and an overlay scrollbar, as Chromium and Telegram
  Desktop have; horizontal lists scroll with the vertical wheel. The
  wheel's animation is Chromium's (`wheel.go`): ease-in-out over 200 ms
  for a notch of 120 Dp, shorter for more, and a notch that comes while
  it runs moves the target on at the velocity the list has. How far each
  device scrolls, and the measurements against Chrome, are in
  `docs/SCROLLING.md`. `scroll_test.go`, `drag_test.go`, `wheel_test.go`.
  A press of the middle button scrolls it by the pointer, as Chromium's
  autoscroll: a mark where it was pressed, a dead zone of 15 dp, faster
  the farther the pointer goes; a click leaves it scrolling until a press
  or the wheel, a drag until the button is let go. An element that takes
  the middle button for itself calls `CancelAutoscroll` in the frame of
  the press. `autoscroll.go`, `autoscroll_test.go`. `StopWheel` ends a
  wheel's scrolling, for the list to be put elsewhere.

## Keyboard

- `wdk/keynav`: moves the focus over what a window shows with the arrows, and
  a cursor over the rows under a search field and the items of a menu, which
  do not take the focus; scrolls lists for it, keeps Tab in a dialog, and has
  Enter click a dialog's main button. Gio's window does Tab alone on a
  desktop. Where the elements are is read by a private `input.Router` from the
  operations of the frame, only when a key asks. `keynav_test.go`.
- `wdk/focus.go`: `FocusRing`, the mark of the focus inside an element's edge,
  and `ClickArea`, which takes clicks and never the focus.
- `widget/button`: a ring marks the focused button, for which the theme had
  colors and nothing drew one; `Clickable` tells what takes its input.
- `widget/button`, `widget/checkbox`, `widget/radio`, `widget/toggle`: take
  part in `wdk/keynav`, and the last three show the focus under the pointer
  too, where the hover hid it.
- `widget/scroll`: lists take part; `OneStop` makes one a single stop of Tab.
- `widget/overlay`: the scrim is a `ClickArea`: Tab came to it unseen, and
  Enter closed what was over it.

## Accessibility

- `wdk.Semantic` (`wdk/semantic.go`) declares a control to accessibility —
  its class, label and selection — in the area of its input (`Add`), or
  lays out a control that takes no input, a disabled one, in an area of
  its own (`Layout`). The base declared almost nothing: a clickable was a
  nameless node of the router's semantic tree.
- `widget/button`: a button is a `semantic.Button` named by its label,
  an icon-only one by what its icon stands for; disabled, it is still
  there, disabled.
- `widget/checkbox`, `widget/toggle`, `widget/radio`: each option is a
  `CheckBox`, `Switch` or `RadioButton` named by its label and selected
  when on; disabled options stay, disabled. `toggle.Toggle.LayoutNamed`
  is `LayoutWithLabel` with the names of the switches, which a custom
  label cannot give.
- `widget/tab`, `widget/search`: the class and the label were added
  before the item's `Clickable.Layout`, on the area around it, and the
  tab's label on its text's line: they are declared inside the
  clickable, and the active tab, which takes no input, keeps a node,
  selected. `widget/rail`: a rail button is a button named by its label,
  selected when active.
- `widget/slider`: `Slider.Label` names the slider, told as its label and,
  described, its value (Gio has no class for a slider).
- `wdk.EditorPresentation.Label` names the editor, through the fork's
  `widget.Editor.Label`; `widget/input` gives it the field's label,
  `widget/search` its supporting text.

## Tests

- `wdk/block`: `TestPadding_layout_LTR` and `_RTL` failed at the base
  commit already. Upstream took the clipping out of `Padding` (`69641f4`,
  "remove clip behavior from Padding") and let it pad a widget with no
  size (`d25314f`, "allow empty Padding widget"), and left 14 cases
  expecting both, with `getClipBaseline`, called by nothing. The cases
  expect what `Padding` does now (the widget's size and the padding, the
  padding's offset, the baseline above the bottom padding), and the
  function is gone. `line.go` returned after a `panic`, which `go vet`
  called unreachable.
