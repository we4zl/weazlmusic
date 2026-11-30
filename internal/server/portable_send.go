package server

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
)

type podSend struct {
	Kind         string   `json:"kind"`
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Tracks       []string `json:"tracks"`
	Receipt      string   `json:"receipt"`
	Drop         bool     `json:"drop,omitempty"`
	Hidden       bool     `json:"hidden,omitempty"`
	Settled      bool     `json:"settled,omitempty"`
	WasDelivered bool     `json:"wasDelivered,omitempty"`
}

func (a *apiV1) podSendQueue(se *session) ([]podSend, error) {
	var sends []podSend
	err := a.get("pod-sends", se.podKey(se.stateKey()), accountID(se.User), &sends)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return sends, err
}

func (a *apiV1) pendingPodSends(se *session) ([]podSend, error) {
	queue, err := a.podSendQueue(se)
	return slices.DeleteFunc(queue, func(item podSend) bool { return item.Settled }), err
}

func (a *apiV1) savePodSends(w http.ResponseWriter, se *session, sends []podSend) {
	if a.put("pod-sends", se.podKey(se.stateKey()), accountID(se.User), sends) != nil {
		verror(w, 503, "storage_unavailable", "Could not save the pod sync queue.")
		return
	}
	w.WriteHeader(204)
}

// The v1 mutation handler serializes enqueues with dock confirmations.
func (a *apiV1) enqueuePod(w http.ResponseWriter, r *http.Request, se *session) {
	if se.PodID == "" && !a.legacyPodPaired(se) {
		verror(w, 403, "unavailable", "This dock is paired with another library.")
		return
	}
	var item podSend
	if decode(r, &item) != nil || !slices.Contains([]string{"album", "playlist", "track"}, item.Kind) || strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Name) == "" || len(item.Tracks) == 0 || slices.Contains(item.Tracks, "") || (item.Kind == "track" && (len(item.Tracks) != 1 || item.Tracks[0] != item.ID)) {
		verror(w, 422, "invalid", "Select a playable track, album or playlist.")
		return
	}
	item.Receipt = r.Header.Get("Idempotency-Key")
	item.Drop, item.Hidden = false, false
	item.Settled, item.WasDelivered = false, false
	pending, err := a.podSendQueue(se)
	if err != nil {
		verror(w, 503, "storage_unavailable", "Could not read the pod sync queue.")
		return
	}
	for i, existing := range pending {
		if item.Kind == existing.Kind && item.ID == existing.ID {
			pending[i] = item
			a.savePodSends(w, se, pending)
			return
		}
	}
	a.savePodSends(w, se, append(pending, item))
}

func (a *apiV1) confirmPodSends(w http.ResponseWriter, r *http.Request, se *session) {
	var delivered []string
	if decode(r, &delivered) != nil {
		verror(w, 422, "invalid", "Invalid delivery receipts.")
		return
	}
	receipts := make(map[string]bool, len(delivered))
	for _, id := range delivered {
		receipts[id] = true
	}
	pending, err := a.podSendQueue(se)
	if err != nil {
		verror(w, 503, "storage_unavailable", "Could not read the pod sync queue.")
		return
	}
	if se.PodID != "" || a.legacyPodPaired(se) {
		var additions []podSend
		for _, item := range pending {
			if !item.Settled && receipts[item.Receipt] {
				additions = append(additions, item)
			}
		}
		if len(additions) > 0 {
			desired, err := a.desiredSends(se, additions)
			if err != nil || a.put("pod-delivered-content", se.podKey(se.stateKey()), accountID(se.User), desired) != nil {
				verror(w, 503, "storage", "Cannot retain delivered selections.")
				return
			}
		}
	}
	for i := range pending {
		if pending[i].Drop && receipts[pending[i].Receipt] {
			pending[i].Settled = true
		}
	}
	pending = slices.DeleteFunc(pending, func(item podSend) bool {
		return receipts[item.Receipt] && (!item.Drop || item.Hidden)
	})
	a.savePodSends(w, se, pending)
}

// Counts describe confirmed track writes for a pending receipt. Keeping them apart
// from podSend prevents progress updates from changing the music content revision.
func (a *apiV1) albumProgress(se *session) (map[string]int, error) {
	counts := map[string]int{}
	err := a.get("pod-album-progress", se.podKey(se.stateKey()), accountID(se.User), &counts)
	if errors.Is(err, sql.ErrNoRows) {
		return counts, nil
	}
	return counts, err
}

func (a *apiV1) reportAlbumProgress(w http.ResponseWriter, r *http.Request, se *session) {
	var update struct {
		Receipt   string
		Completed *int
	}
	if decode(r, &update) != nil || update.Receipt == "" || update.Completed == nil || *update.Completed < 0 {
		verror(w, 422, "invalid", "Invalid album progress.")
		return
	}
	pending, err := a.pendingPodSends(se)
	if err != nil {
		verror(w, 503, "storage", "Cannot read album queue.")
		return
	}
	counts, err := a.albumProgress(se)
	if err != nil {
		verror(w, 503, "storage", "Cannot read album progress.")
		return
	}
	live := map[string]int{}
	found := false
	for _, item := range pending {
		if item.Kind != "album" || item.Drop {
			continue
		}
		if n, ok := counts[item.Receipt]; ok {
			live[item.Receipt] = n
		}
		if update.Receipt != item.Receipt {
			continue
		}
		if *update.Completed > len(item.Tracks) {
			verror(w, 422, "invalid", "Track count exceeds this album.")
			return
		}
		live[item.Receipt] = *update.Completed
		found = true
	}
	// A late report can arrive after delivery, Drop, or a newer send.
	if found && a.put("pod-album-progress", se.podKey(se.stateKey()), accountID(se.User), live) != nil {
		verror(w, 503, "storage", "Cannot save album progress.")
		return
	}
	w.WriteHeader(204)
}
