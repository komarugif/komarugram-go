// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package install

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"komarugram/assets"
	"komarugram/internal/appicon"
	"komarugram/internal/messenger/localization"
	"komarugram/pkg/program"
)

const supported = true

func packaged() bool { return false }

// On Linux the program is komarugram in its folder, with its icon beside
// it: the logo is not square, so it has no place among hicolor's sizes,
// and the desktop file names it by its path.
const (
	exeName  = "komarugram"
	iconName = "komarugram.png"
	// newYearIconName is the icon of the New Year, put there by ShowIcon.
	newYearIconName = "komarugram-newyear.png"
	// exeKey is the desktop file's own key with the installed program's
	// path, which Find reads; madeKey tells that the installation made
	// its folder.
	exeKey  = "X-KomaruGram-Exe"
	madeKey = "X-KomaruGram-Made-Folder"
)

func userDir() string {
	return filepath.Join(dataHome(), appName)
}

// dataHome is $XDG_DATA_HOME, ~/.local/share by default.
func dataHome() string {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share")
}

// entryPath is the desktop file of the applications menu. It is also the
// registration: without the menu entry it is there, hidden.
func entryPath() string {
	return filepath.Join(dataHome(), "applications", id+".desktop")
}

// desktopDir is the user's desktop, as xdg-user-dirs names it.
func desktopDir() string {
	home, _ := os.UserHomeDir()
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	if dir := userDirsDesktop(filepath.Join(config, "user-dirs.dirs"), home); dir != "" {
		return dir
	}
	return filepath.Join(home, "Desktop")
}

// userDirsDesktop reads XDG_DESKTOP_DIR from the user-dirs.dirs file at
// path: a line such as XDG_DESKTOP_DIR="$HOME/Рабочий стол".
func userDirsDesktop(path, home string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		value, ok := strings.CutPrefix(line, "XDG_DESKTOP_DIR=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"`)
		value = strings.ReplaceAll(value, `\"`, `"`)
		if rest, ok := strings.CutPrefix(value, "$HOME"); ok {
			value = home + rest
		}
		if !filepath.IsAbs(value) || filepath.Clean(value) == filepath.Clean(home) {
			// xdg-user-dirs points a directory it has none for at home.
			return ""
		}
		return value
	}
	return ""
}

func shortcutPath() string {
	return filepath.Join(desktopDir(), id+".desktop")
}

func install(ctx context.Context, self, dir string, o Options) (string, error) {
	if err := writable(dir); err != nil {
		return "", err
	}
	existing, installed := Find()
	made := madeFolder(dir, existing, installed)
	exe := filepath.Join(dir, exeName)
	if err := copyProgram(self, exe); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, iconName), assets.LogoRound, 0o644); err != nil {
		return "", err
	}
	entry := desktopEntry(listName, exe, filepath.Join(dir, iconName), !o.Menu, made)
	if err := writeEntry(entryPath(), entry, 0o644); err != nil {
		return "", err
	}
	shortcut := shortcutPath()
	if o.Desktop {
		if err := writeEntry(shortcut, desktopEntry(appName, exe, filepath.Join(dir, iconName), false, made), 0o755); err != nil {
			return "", err
		}
		trust(ctx, shortcut)
	} else if err := os.Remove(shortcut); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return exe, nil
}

func writeEntry(path, entry string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(entry), mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

// trust marks the launcher on the desktop as one the user allowed, as the
// file managers do when asked: GNOME's by metadata::trusted, Xfce's by
// the checksum of the file. Without it they ask before the first start.
func trust(ctx context.Context, path string) {
	if _, err := exec.LookPath("gio"); err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	sum := sha256.Sum256(data)
	for _, args := range [][]string{
		{"set", path, "metadata::trusted", "true"},
		{"set", "-t", "string", path, "metadata::xfce-exe-checksum", hex.EncodeToString(sum[:])},
	} {
		_ = program.CommandContext(ctx, "gio", args...).Run()
	}
}

// desktopEntry is the desktop file of the program exe, called name,
// hidden from the menu when hidden is set; its action removes the
// program. made records that the installation made the program's folder.
func desktopEntry(name, exe, icon string, hidden, made bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Desktop Entry]\nType=Application\nName=%s\n", name)
	localized(&b, "Comment", "install.comment")
	fmt.Fprintf(&b, "Exec=%s\n", execQuote(exe))
	fmt.Fprintf(&b, "Icon=%s\n", icon)
	b.WriteString("Terminal=false\nCategories=Network;InstantMessaging;Chat;\n")
	if hidden {
		b.WriteString("NoDisplay=true\n")
	}
	fmt.Fprintf(&b, "%s=%s\n", exeKey, exe)
	fmt.Fprintf(&b, "%s=%t\n", madeKey, made)
	b.WriteString("Actions=uninstall;\n\n[Desktop Action uninstall]\n")
	localized(&b, "Name", "install.uninstall_action")
	fmt.Fprintf(&b, "Exec=%s -uninstall\n", execQuote(exe))
	return b.String()
}

// localized writes a desktop file's key with the text of the client's key:
// English for any language, then each language's own.
func localized(b *strings.Builder, key, text string) {
	fmt.Fprintf(b, "%s=%s\n", key, localization.For(string(localization.English)).T(text))
	for _, l := range localization.Languages() {
		if l != localization.English {
			// The specification names a language as POSIX locales do:
			// pt_BR for Telegram's pt-br.
			code, region, _ := strings.Cut(string(l), "-")
			if region != "" {
				code += "_" + strings.ToUpper(region)
			}
			fmt.Fprintf(b, "%s[%s]=%s\n", key, code, localization.For(string(l)).T(text))
		}
	}
}

// execQuote quotes a path for a desktop file's Exec key: in double quotes,
// with `"`, "`", "$" and "\" escaped, and "%" doubled, as the Desktop
// Entry Specification asks.
func execQuote(path string) string {
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`)
	return `"` + r.Replace(path) + `"`
}

// Find is the installed copy, from the desktop file that registers it.
func Find() (Installation, bool) {
	f, err := os.Open(entryPath())
	if err != nil {
		return Installation{}, false
	}
	defer f.Close()
	var inst Installation
	s := bufio.NewScanner(f)
	for s.Scan() {
		if exe, ok := strings.CutPrefix(s.Text(), exeKey+"="); ok && filepath.IsAbs(exe) {
			inst.Dir, inst.Exe = filepath.Dir(exe), exe
		}
		if made, ok := strings.CutPrefix(s.Text(), madeKey+"="); ok {
			inst.MadeFolder = made == "true"
		}
	}
	return inst, inst.Exe != ""
}

// ShowIcon has the desktop files of the installed copy name the icon appicon
// calls name, when this process is that copy: panels show the desktop file's
// icon for its windows, and not theirs (Plasma), and menus know no other.
func ShowIcon(name string) error {
	inst, ok := Find()
	if self, err := os.Executable(); !ok || err != nil || !sameFile(self, inst.Exe) {
		return nil
	}
	file := iconName
	if name == appicon.NewYear {
		file = newYearIconName
		path := filepath.Join(inst.Dir, file)
		if is, err := os.ReadFile(path); err != nil || !bytes.Equal(is, assets.LogoRoundNewYear) {
			if err := os.WriteFile(path, assets.LogoRoundNewYear, 0o644); err != nil {
				return err
			}
		}
	}
	for _, path := range []string{entryPath(), shortcutPath()} {
		changed, err := setEntryIcon(path, filepath.Join(inst.Dir, file))
		if err != nil {
			return err
		}
		if changed && path == shortcutPath() {
			trust(context.Background(), path)
		}
	}
	return nil
}

// setEntryIcon changes the icon of the desktop file at path, if there is one
// with another, and leaves the rest of it as it is. The file is replaced, for
// a desktop not to read half of it.
func setEntryIcon(path, icon string) (bool, error) {
	entry, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	lines := strings.Split(string(entry), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Icon=") })
	if i < 0 || lines[i] == "Icon="+icon {
		return false, nil
	}
	lines[i] = "Icon=" + icon
	next := path + ".new"
	if err := writeEntry(next, strings.Join(lines, "\n"), info.Mode().Perm()); err != nil {
		return false, err
	}
	if err := os.Rename(next, path); err != nil {
		os.Remove(next)
		return false, err
	}
	return true, nil
}

func uninstall(ctx context.Context, inst Installation) error {
	if err := removeProgram(inst, iconName, newYearIconName); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return ErrNeedsAdmin
		}
		return err
	}
	for _, path := range []string{shortcutPath(), entryPath()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
