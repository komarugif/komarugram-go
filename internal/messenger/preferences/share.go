// SPDX-License-Identifier: Unlicense OR MIT

package preferences

import (
	"encoding/json"
	"errors"
	"log"
	"os"
)

// Share has the store read its file again before each change, for a client
// that may run beside another one: writing back what it read as it started
// would undo what the other has changed since. The other one keeps its own
// settings in memory all the same, and does not see the change: see
// docs/TECH_DEBT.md. It is called before the store is used.
func (s *Store) Share() { s.shared = true }

// refreshLocked reads the file of a shared store again. s.mu must be held.
func (s *Store) refreshLocked() {
	if !s.shared || s.path == "" {
		return
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var data fileData
	if err == nil {
		data, err = parse(b, false)
	}
	if err != nil {
		log.Printf("read the settings again: %v", err)
		return
	}
	if data.Accounts == nil {
		data.Accounts = make(map[string]json.RawMessage)
	}
	migrateArchiveVisibility(data.Accounts, data.Global.ChatArchive)
	s.global, s.accounts, s.parsed = data.Global, data.Accounts, nil
}
