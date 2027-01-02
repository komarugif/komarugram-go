# Testing the app live

How to run the client and drive it by hand or by script on the systems
the project is developed on. Moved out of `AGENTS.md`, which links here:
most sessions need none of it. What a render test can show (a screen, a
state, the pointer over an element; `AGENTS.md`, "Commands" and "Tests")
is checked with the render test, not live; this document is for what only
the running client shows: windows, input, the system's integrations, the
platforms' own behaviour.

- `-demo` runs on made-up data, without an account; nothing it does
  reaches Telegram. `-demo-open` opens a chat at a message, by
  `CHAT/MESSAGE` or by the name of one of the demo's (`album`, `sticker`,
  `voice`… : `mockstore.Landmarks`), at the top of the history; `-demo-quiet`
  skips the demo's emoji pack offer:
  `messenger -demo -demo-quiet -demo-open sticker`.
- **Secret chats in the demo of the terminal:** `cli -demo` has one open, one
  invitation and one closed. The other side is a clock: it accepts in three
  seconds, receives, reads and answers. Nothing is encrypted there, so this
  checks the screens alone. The demo with windows has none.
- **Real stickers in the demo:** the chat Rigby has the hundred video stickers
  of `assets/rigby`, one set, in the client with windows and in `cmd/cli`; some
  of them are a set of custom emoji in the picker too
  (`mockstore.Store.UseStickers`). They are read from the repository, not built
  in: run the demo from its root, or there is no such chat, as in a browser and
  on Android.
- Shaped video messages, which Telegram's servers keep off for now:
  `-demo -demo-quiet -demo-open round-shapes` shows a heart, a hexagon, a
  squircle and one that changes its shape every four seconds as it plays.
- To test group message prices in `-demo -demo-quiet`, open Manage Group →
  Permissions. «Команда разработки» starts free. «Клуб Go: обсуждения»
  starts at 25 Stars. Set a price between slider stops, cancel or save,
  reopen and disable the charge. Basic groups have no price switch.
  The demo never charges Stars.
- In `-demo -demo-quiet`, open the management page of «Команда разработки»
  or Material Design. Scroll to Add Group or Add Channel to a Community.
  Create a community, choose visibility and open it from the linked row.
  Add a second chat, try Show as One Chat, then remove the link. Deleting
  a community should leave the chats in the list. «Сообщество Go» has
  two incoming suggestions and an editable admin. «Фотоклуб» requires
  approval and leaves a proposed chat unlinked. Run `cmd/render-all`
  with `-only '^community-manage$'` for the phone screens.
- In `-demo -demo-quiet`, open the menu of someone else's message in «Команда
  разработки» and choose Delete for the dialog of a group's admin. Restricted
  or banned, Анна appears in Manage Group → Permissions. The demo keeps no
  names under reactions: deleting hers takes one of each.
- `-demo -demo-open ephemeral` opens a cycling group with two public
  messages and a private bot exchange. Send `/ticket`, press the button
  below the answer, then try Reply and Delete. The chat list should keep
  the public preview. The demo accepts text replies and simulates reports.
- `-demo -demo-open gigagroup` opens a supergroup with 199,500 members
  as its owner. In Manage Group → Permissions, choose Broadcast group
  to try the conversion. Two more chats in the list show the result as
  an admin and as a member. Restart the demo to undo the conversion.
- In `-demo`, open «Клуб Go: обсуждения» → Manage Group → Appearance.
  This forum has level 10. Try a profile pattern, an emoji status, a
  wallpaper and the `DemoEmoji` pack. Open a topic and use the group tab
  next to recent emoji. In «Команда разработки» (level 0), locked options
  open the group boost link instead.
- **Files of your own in the demo:** `-demo-dir DIR` (or
  `KOMARUGRAM_DEMO_DIR`) shows the files of a directory and those under it,
  read where they are, nothing built in. They are the messages of a chat named
  as the directory, `-demo-open dir`; `.tgs`, silent VP9 `.webm` and `.webp`
  with a longer side of 512 are stickers, and each directory that has some is
  a pack of the picker, which a click on one of them opens. A file named as one
  the demo reads from `assets/` (`stickers/sample.tgs`, `stickers/circle.webm`,
  `video.mp4`) is shown in its place. Names that start with a dot and links are left out, as is all after
  the first 1000 files. A test does the same with `mockstore.Store.UseDir`.
- **Sending gifts in the demo** (`mockstore/gift_send.go`) spends made-up
  Stars, 1000 of them: Мама has a birthday, Дмитрий Козлов refuses gifts,
  Екатерина takes them without words, Сергей Иванов takes limited ones only
  made unique and shows the button in the message field, the channel
  Новости Go takes them. The gift for 100 costs 125 once it is sent. An
  error of Telegram's as the gift's message (`FORM_SUBMIT_DUPLICATE`,
  `API_GIFT_RESTRICTED_UPDATE_APP`…: `DemoGiftRefusals`) has the demo refuse
  with it. On an account a gift spends real Stars: only its owner sends one.
- **Set the demo's settings with a file, not through its Settings page:**
  `-demo-settings FILE` takes JSON of `settings.json`'s form over the
  defaults, in memory alone (nothing is saved), with only what it
  changes: `{"global": {"theme": 2, "language": "en", "video_player":
  "internal"}}`; the demo's account is `"demo"` under `"accounts"`.
  `messenger -demo-settings-defaults` prints every setting at its
  default, in that form, to copy from; what each means is in
  `internal/messenger/preferences` (`Global`, its comments and
  constants). A field the client does not know, a value it does not
  take, or a bad version stops the demo with the reason (inside
  `ghost`, whose reader is its own, an unknown field passes unseen).
  The demo starts with them, as a user's saved settings would; the
  settings it changes while it runs are lost when it ends.
- **A check on a real account runs with `-read-only`:** Telegram gets only
  requests that read (`pkg/middlewares/readonly`), so that opening and
  scrolling chats marks nothing as read, the account does not show online,
  and a click on the wrong place sends nothing: a script's click at a photo
  met a reaction, which was refused. The toast then says that the client only
  reads, and the log names each method refused. The account's local data
  changes as in any run.
- **The client in a terminal** (`cmd/cli`) is driven through a
  pseudo-terminal: a script opens one (Python's `pty`), sets its size
  (`TIOCSWINSZ`), writes keys and reads the screen. `-log FILE` has its log,
  which it does not print over the screen. On a real account check only that
  rows are there and change, not what they say. An empty `WAYLAND_DISPLAY`
  opens the viewer under X11, and both empty stand for SSH without a display.
  Pictures in pixels need a real terminal: `QT_QPA_PLATFORM=xcb konsole
  --separate --nofork -e …` is one of its own, whose window can be captured
  under Wayland too.
  A drop on Konsole is checked with a window that drags `QMimeData` with
  `setUrls` (PyQt5) and `xdotool mousedown`, `mousemove` in steps, `mouseup`.
- `-no-integrations` makes the client find no FFmpeg, player or browser on
  the system, only the paths set in the settings: the way to see it as on a
  machine without them.
- Run the built binary from a scratch directory in the background. The
  demo's sticker and video, and the kitchen's pages, read `assets/` from
  the working directory: start those from the repository's root, the
  binary still built outside the tree.
- Local data is in the user's configuration directory, `komarugram-go` in
  it (accounts, sessions, `history.db.*`), crash reports in the cache
  directory's `komarugram-go/crashes`: `~/.config` and `~/.cache` on Linux,
  `%AppData%` and `%LocalAppData%` on Windows.
- **Claude Desktop on Windows sees `%AppData%` and `%LocalAppData%` through a
  layer of its own.** It is an MSIX package, and a shell it starts reads the
  real profile but writes, renames and deletes into
  `%LocalAppData%\Packages\Claude_*\LocalCache`: what an agent did to
  `%AppData%\komarugram-go` is there only, and the maintainer's Explorer and
  programs do not see it (a "moved" account was a fresh profile to the
  maintainer, and `sign-in returned no user`). Do not move, copy or delete
  the client's local data from an agent's shell, and do not take your own
  listing of it for the maintainer's: give the steps, or put the files in a
  folder outside AppData (the Desktop, the repository) to move. An auth key
  left in the layer is a copy of the real one: remove it. The same goes for
  `-tdata` imports and live checks with the maintainer's account run from
  an agent's shell: they write there too.

On Linux under X11 (checked on XFCE):

- Stop the client with `pkill -x messenger`: `pkill -f <path>` also
  matches, and kills, the shell that runs it.
- Drive a window with `xdotool mousemove --window <id> x y click 1` (client
  coordinates) and `xdotool type`; find it by its title with `wmctrl -l`
  (Gio's windows carry no PID there, `wmctrl -lp` shows 0); screenshot the
  active window with `xfce4-screenshooter -w -s file.png`. The screenshot
  has the window's title bar, about 24 px, above the client area: take it
  off a point read from it before clicking there.
- What the client saves goes into the user's downloads and pictures, which
  `user-dirs.dirs` names: run it with `XDG_CONFIG_HOME` at a directory
  whose `user-dirs.dirs` names scratch ones (`XDG_DOWNLOAD_DIR`,
  `XDG_PICTURES_DIR`).
- Close windows with `wmctrl -i -c <id>`, not `xdotool windowclose`: Gio never
  sees a `DestroyEvent` then.
- The tray (SNI) can be called over D-Bus: `busctl --user call
  org.kde.StatusNotifierItem-<pid>-1 /StatusNotifierItem
  org.kde.StatusNotifierItem Activate ii 0 0`.
- The instance socket is `$XDG_RUNTIME_DIR/komarugram-go.sock`; a path over 107
  bytes fails, so point `XDG_RUNTIME_DIR` at a short symlink when needed.

On KDE Plasma under Wayland (checked on Plasma 6.8, KDE neon, in a VM): the
points above on stopping the client, scratch downloads, the tray and the
socket hold here too. Find out which session you are in with
`echo $XDG_SESSION_TYPE $XDG_CURRENT_DESKTOP`. The tools come from the
distribution: `sudo apt install xdotool wmctrl imagemagick ydotool kdotool`
(`kdotool` from KDE neon's repository; `spectacle`, `qdbus6` and
`kscreen-doctor` come with Plasma).

- **Drive the client through XWayland by default**: started without
  `WAYLAND_DISPLAY`, Gio opens an X11 window, and the X11 tools above
  work on it; XTEST's input reaches XWayland's clients only, not the
  user's Wayland windows:
  `env -u WAYLAND_DISPLAY <binary> -demo -demo-quiet`. A crash leaves a
  report in `~/.cache/komarugram-go/crashes`, which the next start shows
  in a dialog: remove the reports of your own runs.
- Its window: `xdotool search --classname '^messenger$'` (Gio's X11
  windows carry no PID: with other agents' clients open, yours is the
  one not in the list taken before starting it). Activate it
  before typing (`xdotool windowactivate --sync <id>`), click in client
  coordinates (`xdotool mousemove --window <id> x y click 1`, `click 4`
  and `5` for the wheel), and screenshot its client area, without the
  title bar, with `import -window <id> file.png` (ImageMagick): a point
  read from the PNG is the point to click. `xwininfo -id <id>` gives its
  place and size, and `wmctrl -i -c <id>` closes it.
- `xdotool type` of Cyrillic switches the session's layout to the
  Russian one, and what it types before the switch comes out as Latin
  keys (`привет` as `ghbdtn`, `Анна` as `Fyyf`), at `--delay 30` and at
  `--delay 150` alike; typed again, it comes out right. Look at the
  result, and put the layout back afterwards: see the layout point
  below.
- XTEST's input goes to whatever X window is under it: once the client's
  window is gone, `windowactivate` fails, and what follows lands
  elsewhere. Check that the window is there (`wmctrl -l`) before a run
  of clicks and keys.
- `-demo` is one window with no account host behind it: closing the main
  window ends the process, the music player's window too.
  What must go on without the main window is checked by the tests, not
  in the demo.
- **Natively under Wayland**, for what depends on it (the surface's size,
  scaling, the clipboard, decorations): `kdotool` finds windows through
  KWin (`kdotool search --all --pid <pid> --class messenger`, by the PID
  of the client you started: other agents' clients may be open too;
  `getwindowgeometry`, `windowactivate`, `windowclose`,
  `getmouselocation`), and
  `spectacle -b -n -a -e -S -o file.png` saves the active window's client
  area. KWin draws the title bar, 28 px here: the client's origin on the
  screen is the window's position from `getwindowgeometry` plus that
  bar's height.
- Native input goes through `/dev/uinput`, which the user's session may
  write to (`getfacl /dev/uinput`), as a real device, in screen
  coordinates, with the user's own pointer: say so before using it.
  `ydotool key` and `ydotool type` work; `ydotool mousemove` of Ubuntu's
  0.1.8 does not: it moves the pointer to the corner and then by x, y,
  and KWin keeps only the first move, so the pointer stays at (1, 1).
  `cmd/uinput-pointer` moves and clicks instead: a uinput mouse of
  absolute position, the size of the screen (`kscreen-doctor -o`), that
  does the actions given and goes. Build it outside the tree, and give
  points of the client with `-origin` at its origin on the screen:
  `uinput-pointer -origin 360,87 move 250 258 click`; `glide X Y MS`
  between `down` and `up` drags, `click right`, `wheel N` (up for N > 0).
  Each run adds a mouse, which KWin takes ~100 ms to use (it waits
  500 ms): give a run all the actions of a step.
- `ydotool` sends key codes, which the active layout turns into text:
  with the Russian layout `hello` came out as `руддщ`. The layout is
  `qdbus6 org.kde.keyboard /Layouts org.kde.KeyboardLayouts.getLayout`
  (an index into the layouts in `~/.config/kxkbrc`) and `setLayout <n>`;
  put back the layout found.
- Not tried here, and said not to work on KWin: `grim` (wlroots' screen
  capture only) and `wtype` (a virtual keyboard protocol KWin does not
  offer to clients).

## A Plasma of its own, with no screen

For what depends on the desktop and not on the user's hands: the panel, the
tray, the task manager, a light and a dark theme, a copy "installed" by its
desktop file. KWin draws a whole desktop into memory (`--virtual`), beside
the user's session and unseen by it, so nothing of theirs is switched or
clicked. Checked on Plasma 6.8.

Save the two scripts into a scratch directory, not into the tree, and run
`./nested.sh NAME org.kde.breeze.desktop /path/to/messenger -demo -demo-quiet -demo-notify 1h`
(the demo has a tray only with `-demo-notify`); the dark theme is
`org.kde.breezedark.desktop`. The picture is `NAME.png` beside them, some
20 s later.

`nested.sh` makes the surroundings, and takes down what is left after:

```sh
#!/bin/bash
D=$(dirname "$(realpath "$0")"); H=$D/home
rm -rf "$H"; mkdir -p "$H"/{config,cache,data,state,run}; chmod 700 "$H/run"
env -i PATH="$PATH" LANG="$LANG" USER="$USER" HOME="$H" \
  XDG_CONFIG_HOME="$H/config" XDG_CACHE_HOME="$H/cache" XDG_DATA_HOME="$H/data" \
  XDG_STATE_HOME="$H/state" XDG_RUNTIME_DIR="$H/run" XDG_DATA_DIRS=/usr/local/share:/usr/share \
  XDG_SESSION_TYPE=wayland XDG_CURRENT_DESKTOP=KDE KDE_FULL_SESSION=true KDE_SESSION_VERSION=6 \
  KWIN_SCREENSHOT_NO_PERMISSION_CHECKS=1 \
  timeout -k 5 80 dbus-run-session -- "$D/session.sh" "$@" >"$D/bus.log" 2>&1
for p in $(pgrep -u "$USER"); do
  grep -qzxF "XDG_RUNTIME_DIR=$H/run" "/proc/$p/environ" 2>/dev/null && kill "$p"
done
true
```

`session.sh` is the session itself:

```sh
#!/bin/bash
D=$(dirname "$(realpath "$0")"); name=$1 look=$2; shift 2
kwin_wayland --virtual --width 1280 --height 800 --no-lockscreen --socket nested --xwayland >"$D/kwin.log" 2>&1 &
sleep 3
export WAYLAND_DISPLAY=nested QT_QPA_PLATFORM=wayland
dbus-update-activation-environment WAYLAND_DISPLAY QT_QPA_PLATFORM
plasma-apply-lookandfeel -a "$look"
kbuildsycoca6
kded6 >"$D/kded.log" 2>&1 &
sleep 1
plasmashell >"$D/shell.log" 2>&1 &
sleep 9
"$@" >"$D/client.log" 2>&1 &
sleep 7
spectacle -b -n -f -o "$D/$name.png"
```

- **`dbus-update-activation-environment` before anything of Plasma.** The
  services D-Bus starts (the activity manager, the portal) have the bus's
  environment, which knows no display: without it they crash one after
  another, a core dump each, and `plasmashell` waits for them with no panel
  and no word in its log.
- **`kded6` is the tray**: the watcher of StatusNotifierItem is in it.
- **`env -i`, and every `XDG_*` directory apart.** Without them the services
  take the user's `WAYLAND_DISPLAY`, read the user's configuration, and write
  there. The settings of the client are apart too, so the real client may be
  started, not only the demo: it has no account there.
- **Services outlive the session** (`kdeconnectd`, `ksecretd`,
  `kactivitymanagerd`, the portal), and the user's own have the same names:
  tell them apart by the environment, as the loop does, never by the name.
  `kdeconnectd` starts because `kded6` asks for it.
- To see a change, take more pictures from `session.sh`, with `sleep` between
  them. Nothing clicks there: `xdotool`, `kdotool` and `/dev/uinput` reach
  the user's session, not this one. What needs a click is set by
  `-demo-settings`, or done by a small program of your own.
- An installed copy: a desktop file in `home/data/applications`, written by
  `session.sh` before `kbuildsycoca6`, since `nested.sh` starts from an empty
  home. Plasma shows its icon for the windows of the program its `Exec` names,
  whatever icon the window sets.
- It draws without a GPU: do not measure speed there.
