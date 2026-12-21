// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	_ "github.com/ncruces/go-sqlite3/driver"

	"komarugram/internal/messenger/model"
)

type testnetJournal struct{ db *sql.DB }

func openTestnetJournal(path string) (*testnetJournal, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS journal (
		record_id TEXT NOT NULL, slot TEXT NOT NULL,
		version TEXT NOT NULL, payload BLOB NOT NULL,
		PRIMARY KEY (record_id, slot)
	)`); err != nil {
		db.Close()
		return nil, err
	}
	return &testnetJournal{db: db}, nil
}

const journalSelect = "SELECT version, payload FROM journal WHERE record_id = ? AND slot = ?"

func scanJournalRecord(row *sql.Row) (record JournalRecord, found bool, err error) {
	err = row.Scan(&record.Version, &record.Payload)
	if errors.Is(err, sql.ErrNoRows) {
		return record, false, nil
	}
	return record, err == nil, err
}

func (j *testnetJournal) Load(recordID, slot string) (JournalRecord, bool, error) {
	return scanJournalRecord(j.db.QueryRow(journalSelect, recordID, slot))
}

// transferDetails reads the public fields of the exact one-message transfer
// after the engine has resolved the operation. The engine owns the payload.
func (j *testnetJournal) transferDetails(recordID, operationID string) (string, uint64) {
	record, found, err := j.Load(recordID, "outgoing-transfer")
	if err != nil || !found {
		return "", 0
	}
	var send struct {
		OperationID string `json:"operation_id"`
		Messages    []struct {
			Destination string
			Amount      struct {
				Kind, Nanograms string
			}
		}
	}
	if json.Unmarshal(record.Payload, &send) != nil || send.OperationID != operationID ||
		len(send.Messages) != 1 || send.Messages[0].Amount.Kind != "exact" {
		return "", 0
	}
	message := send.Messages[0]
	recipient := model.WalletTestnetAddress(message.Destination)
	amount, err := strconv.ParseUint(message.Amount.Nanograms, 10, 64)
	if recipient == "" || err != nil {
		return "", 0
	}
	return recipient, amount
}

func (j *testnetJournal) CompareExchange(m JournalMutation) (JournalResult, error) {
	tx, err := j.db.Begin()
	if err != nil {
		return JournalResult{}, err
	}
	defer tx.Rollback()

	version := strconv.FormatUint(m.Replacement.Version, 10)
	var write sql.Result
	if m.ExpectedVersion == nil {
		write, err = tx.Exec(`INSERT INTO journal(record_id, slot, version, payload) VALUES (?, ?, ?, ?)
			ON CONFLICT (record_id, slot) DO NOTHING`, m.RecordID, m.Slot, version, m.Replacement.Payload)
	} else {
		write, err = tx.Exec(`UPDATE journal SET version = ?, payload = ?
			WHERE record_id = ? AND slot = ? AND version = ?`, version, m.Replacement.Payload,
			m.RecordID, m.Slot, strconv.FormatUint(*m.ExpectedVersion, 10))
	}
	if err != nil {
		return JournalResult{}, err
	}
	changed, err := write.RowsAffected()
	if err != nil {
		return JournalResult{}, err
	}
	record, found, err := scanJournalRecord(tx.QueryRow(journalSelect, m.RecordID, m.Slot))
	if err != nil {
		return JournalResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return JournalResult{}, err
	}
	result := JournalResult{Applied: changed != 0}
	if found {
		result.Current = &record
	}
	return result, nil
}
