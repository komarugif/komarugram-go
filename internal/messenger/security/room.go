// SPDX-License-Identifier: Unlicense OR MIT

package security

import (
	"errors"
	"fmt"
)

// RoomError is a switch of the protection the disk has no room for: the
// local data are copied before the old ones go.
type RoomError struct {
	// Need is the room it takes, and Free what there is, in bytes.
	Need, Free int64
}

func (e *RoomError) Error() string {
	return fmt.Sprintf("security: the disk has no room to copy the local data: %d bytes free, %d needed", e.Free, e.Need)
}

// SetSwitchCheck installs what tells, before protection is enabled or
// disabled, whether it can be: a RoomError where the disk has no room for it,
// as begun without, it would stop halfway, and the accounts would not open
// until there is some; ErrInUse where another process has an account open.
func (m *Manager) SetSwitchCheck(check func(enable bool) error) {
	m.mu.Lock()
	m.switchCheck = check
	m.mu.Unlock()
}

// checkSwitch is what SetSwitchCheck installed.
func (m *Manager) checkSwitch(enable bool) error {
	m.mu.Lock()
	check := m.switchCheck
	m.mu.Unlock()
	if check == nil {
		return nil
	}
	return check(enable)
}

// missingRoom is how many bytes err, a RoomError, lacks; 0 for any other.
func missingRoom(err error) int64 {
	var room *RoomError
	if !errors.As(err, &room) {
		return 0
	}
	return max(1<<20, room.Need-room.Free)
}
