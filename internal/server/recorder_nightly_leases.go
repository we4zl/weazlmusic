package server

import (
	"encoding/json"
	"errors"
	"time"
)

const nightlyTransferKind = "nightly-transfer"

type nightlyTransfer struct {
	Revision string
	Player   string
	Expires  time.Time
}

func nightlyTransferID(revision, player string) string { return digest(revision + "/" + player) }

// The scheduler and dock handlers call these methods under a.mu.
func (a *apiV1) pinNightly(ed preparedNightly, player string) error {
	pin := nightlyTransfer{ed.Revision, player, a.now().Add(3 * time.Hour)}
	return a.put(nightlyTransferKind, nightlyTransferID(ed.Revision, player), ed.Account, pin)
}

func (a *apiV1) releaseNightly(owner, revision, player string) error {
	_, err := a.db.Exec("DELETE FROM records WHERE kind=? AND id=? AND owner=?",
		nightlyTransferKind, nightlyTransferID(revision, player), owner)
	return err
}

func (a *apiV1) nightlyTransferActive(ed preparedNightly, player string) bool {
	var pin nightlyTransfer
	err := a.get(nightlyTransferKind, nightlyTransferID(ed.Revision, player), ed.Account, &pin)
	return err == nil && pin.Revision == ed.Revision && pin.Player == player && pin.Expires.After(a.now())
}

func (a *apiV1) activeNightlyTransfers(now time.Time) (map[string]bool, error) {
	rows, err := a.list(nightlyTransferKind, "*")
	if err != nil {
		return nil, err
	}
	active := map[string]bool{}
	for _, row := range rows {
		var pin nightlyTransfer
		if json.Unmarshal(row, &pin) != nil || !validRevision(pin.Revision) || pin.Player == "" {
			return nil, errors.New("invalid nightly transfer")
		}
		if pin.Expires.After(now) {
			active[pin.Revision] = true
		} else if _, err := a.db.Exec("DELETE FROM records WHERE kind=? AND id=?", nightlyTransferKind,
			nightlyTransferID(pin.Revision, pin.Player)); err != nil {
			return nil, err
		}
	}
	return active, nil
}

// Legacy rollover must leave prepared artifacts' source captures to the
// prepared edition collector, which also checks transfer leases.
func (a *apiV1) preparedNightlySources() (map[string]bool, error) {
	rows, err := a.list(nightlyArtifactKind, "*")
	if err != nil {
		return nil, err
	}
	sources := map[string]bool{}
	for _, row := range rows {
		var pack preparedNightly
		if err := json.Unmarshal(row, &pack); err != nil {
			return nil, err
		}
		sources[pack.Manifest.Session] = true
	}
	for _, id := range a.nightlyPack.active {
		sources[id] = true
	}
	return sources, nil
}
