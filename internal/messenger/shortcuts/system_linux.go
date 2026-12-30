//go:build linux && !android

// SPDX-License-Identifier: Unlicense OR MIT
package shortcuts

import (
	"context"
	"github.com/godbus/dbus/v5"
	"strconv"
	"strings"
)

// Only query already-running services. In particular never activate
// kglobalacceld on another desktop, bind, steal or unregister a shortcut.
func CheckSystem(ctx context.Context, chords []Chord) SystemReport {
	out := SystemReport{Checked: map[Chord]bool{}, Occupied: map[Chord]bool{}}
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return out
	}
	defer conn.Close()
	has := func(name string) bool {
		var present bool
		_ = conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", dbus.FlagNoAutoStart, name).Store(&present)
		return present
	}
	if has("org.freedesktop.portal.Desktop") {
		var v dbus.Variant
		if conn.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, "org.freedesktop.portal.GlobalShortcuts", "version").Store(&v) == nil {
			out.PortalVersion, _ = v.Value().(uint32)
		}
	}
	if !has("org.kde.kglobalaccel") {
		return out
	}
	out.KDE = true
	obj := conn.Object("org.kde.kglobalaccel", "/kglobalaccel")
	for _, chord := range chords {
		code, ok := QtKey(chord)
		if !ok {
			continue
		}
		var available bool
		if obj.CallWithContext(ctx, "org.kde.KGlobalAccel.isGlobalShortcutAvailable", dbus.FlagNoAutoStart, code, "").Store(&available) == nil {
			out.Checked[chord] = true
			out.Occupied[chord] = !available
		}
		if ctx.Err() != nil {
			break
		}
	}
	if len(out.Checked) == 0 {
		out.KDE = false
	}
	return out
}

// QtKey encodes a single QKeySequence stroke for KDE's advisory query. These
// logical US labels cannot enumerate all layout-dependent physical conflicts.
func QtKey(chord Chord) (int32, bool) {
	k := int32(0)
	if len(chord.Key) == 1 {
		k = int32(chord.Key[0])
	} else if strings.HasPrefix(string(chord.Key), "F") {
		n, err := strconv.Atoi(string(chord.Key[1:]))
		if err == nil && n >= 1 && n <= 24 {
			k = 0x01000030 + int32(n-1)
		}
	} else {
		k = map[Key]int32{LeftArrow: 0x01000012, UpArrow: 0x01000013, RightArrow: 0x01000014, DownArrow: 0x01000015, Home: 0x01000010, End: 0x01000011, PageUp: 0x01000016, PageDown: 0x01000017, Space: 0x20}[chord.Key]
	}
	if k == 0 || chord.Modifiers&^AllModifiers != 0 {
		return 0, false
	}
	for _, v := range []struct {
		m  Modifiers
		qt int32
	}{{ModShift, 0x02000000}, {ModCtrl, 0x04000000}, {ModAlt, 0x08000000}, {ModSuper, 0x10000000}, {ModCommand, 0x10000000}} {
		if chord.Modifiers.Contain(v.m) {
			k |= v.qt
		}
	}
	return k, true
}
