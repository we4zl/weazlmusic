package server

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
)

func (a *apiV1) requireCatalogDock(w http.ResponseWriter, r *http.Request, se *session) bool {
	if r.URL.Query().Get("catalog") == "1" {
		return true
	}
	var required bool
	err := a.get("pod-catalog-sync", se.podKey(se.stateKey()), accountID(se.User), &required)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		verror(w, 503, "storage", "Could not read the player’s sync requirements.")
		return false
	}
	if required {
		verror(w, 409, "update_dock", "Update the dock helper to sync this player’s album removals.")
	}
	return !required
}

func (a *apiV1) dropPodAlbum(w http.ResponseWriter, r *http.Request, se *session) {
	if !a.podPaired(se) {
		verror(w, 403, "unavailable", "Pair this player first.")
		return
	}
	var input struct {
		ID, Action string
	}
	if decode(r, &input) != nil || input.ID == "" || !slices.Contains([]string{"drop", "undo", "dismiss"}, input.Action) {
		verror(w, 422, "invalid", "Choose an album and a sync action.")
		return
	}
	pending, err := a.podSendQueue(se)
	delivered, readErr := a.desiredSends(se, nil)
	if err != nil || readErr != nil {
		verror(w, 503, "storage", "Could not read the player’s album selections.")
		return
	}
	match := func(item podSend) bool { return item.Kind == "album" && item.ID == input.ID }
	i, d := slices.IndexFunc(pending, match), slices.IndexFunc(delivered, match)
	switch input.Action {
	case "drop":
		if i < 0 && d < 0 {
			verror(w, 404, "not_found", "Album is not selected for this player.")
			return
		}
		var item podSend
		if i >= 0 {
			item = pending[i]
			if item.Drop {
				w.WriteHeader(204)
				return
			}
			pending = slices.Delete(pending, i, i+1)
		} else {
			item = delivered[d]
		}
		item.Drop, item.Receipt, item.WasDelivered = true, randomID(), d >= 0
		pending = append(pending, item)
	case "undo":
		if i < 0 || !pending[i].Drop {
			verror(w, 409, "version_conflict", "That drop has already been processed. Send the album again from your library.")
			return
		}
		pending[i].Drop, pending[i].Hidden, pending[i].Receipt = false, false, randomID()
		pending[i].Settled, pending[i].WasDelivered = false, false
		if d >= 0 && slices.Equal(pending[i].Tracks, delivered[d].Tracks) {
			pending = slices.Delete(pending, i, i+1)
		}
	case "dismiss":
		if i >= 0 && pending[i].Drop && d < 0 {
			if pending[i].Settled {
				pending = slices.Delete(pending, i, i+1)
			} else {
				pending[i].Hidden = true
			}
		}
	}
	if err = a.put("pod-catalog-sync", se.podKey(se.stateKey()), accountID(se.User), true); err != nil {
		verror(w, 503, "storage", "Could not enable catalog reconciliation.")
		return
	}
	a.savePodSends(w, se, pending)
}
