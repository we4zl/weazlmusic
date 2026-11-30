package server

import (
	"database/sql"
	"errors"
)

const nightlySelectionKind = "nightly-selection"

func nightlyKey(user, library string) string {
	return digest(accountID(user) + "/" + library)
}

func (a *apiV1) selectedNightly(user, library string) (string, bool, error) {
	var id string
	err := a.get(nightlySelectionKind, nightlyKey(user, library), accountID(user), &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

func (a *apiV1) writeNightlySelection(tx *sql.Tx, s recordingSchedule, id string) error {
	body, err := a.seal(id)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO records VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET body=excluded.body",
		nightlySelectionKind, nightlyKey(s.Username, s.Library), accountID(s.Username), body)
	return err
}

func (a *apiV1) migrateNightlySelection(s recordingSchedule) error {
	_, initialized, err := a.selectedNightly(s.Username, s.Library)
	if err != nil || initialized {
		return err
	}
	return a.put(nightlySelectionKind, nightlyKey(s.Username, s.Library), accountID(s.Username), s.ID)
}

func nightlySelectionEdit(s recordingSchedule, preference *bool, current string, initialized bool) []string {
	recurring := s.Rule.Kind != "once"
	if recurring && (preference != nil && *preference || preference == nil && !initialized) {
		return []string{s.ID}
	}
	if current == s.ID && (!recurring || preference != nil && !*preference) ||
		recurring && !initialized && preference != nil && !*preference {
		return []string{""}
	}
	return nil
}
