package server

import (
	"encoding/json"
	"net/http"
	"slices"
)

type podSelectionSource struct {
	Name   string   `json:"name"`
	Tracks []string `json:"tracks"`
}

func podAlbumSources(album podSend, desired []podSend, queue []string) []podSelectionSource {
	var sources []podSelectionSource
	add := func(name string, tracks []string) {
		var kept []string
		for _, id := range album.Tracks {
			if slices.Contains(tracks, id) {
				kept = append(kept, id)
			}
		}
		if len(kept) > 0 {
			sources = append(sources, podSelectionSource{name, kept})
		}
	}
	add("Desktop queue", queue)
	for _, item := range desired {
		switch item.Kind {
		case "playlist":
			add(item.Name, item.Tracks)
		case "track":
			add("Sent songs", item.Tracks)
		case "album":
			if item.ID != album.ID {
				add(item.Name, item.Tracks)
			}
		}
	}
	return sources
}

// The library is scoped to the selected pod and account. Pending replacements
// take precedence over delivered snapshots without claiming they are on card.
func (a *apiV1) portableLibrary(w http.ResponseWriter, r *http.Request, se *session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if se.PodID == "" && !a.legacyPodPaired(se) {
		verror(w, 403, "unavailable", "This dock is paired with another library.")
		return
	}
	pending, err := a.podSendQueue(se)
	if err != nil {
		verror(w, 503, "storage_unavailable", "Could not read sent selections.")
		return
	}
	desired, err := a.desiredSends(se, pending)
	if err != nil {
		verror(w, 503, "storage_unavailable", "Could not read delivered selections.")
		return
	}
	counts, err := a.albumProgress(se)
	if err != nil {
		verror(w, 503, "storage", "Cannot read album progress.")
		return
	}
	type selection struct {
		Completed int                  `json:"completed,omitempty"`
		ID        string               `json:"id"`
		Name      string               `json:"name"`
		Kind      string               `json:"kind"`
		Tracks    []string             `json:"tracks"`
		Status    string               `json:"status"`
		Sources   []podSelectionSource `json:"sources,omitempty"`
	}
	out := map[string][]selection{"albums": {}, "playlists": {}, "tracks": {}}
	queued := map[[2]string]string{}
	for _, item := range pending {
		queued[[2]string{item.Kind, item.ID}] = item.Receipt
	}
	var queue []string
	if _, bookmark, err := a.dockBookmark(se); err == nil {
		for _, raw := range append([]json.RawMessage{bookmark.Current}, bookmark.Queue...) {
			var item struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &item) == nil && item.ID != "" {
				queue = append(queue, item.ID)
			}
		}
	}
	for _, item := range desired {
		key := map[string]string{"album": "albums", "playlist": "playlists", "track": "tracks"}[item.Kind]
		if key == "" {
			continue
		}
		state := "delivered"
		completed := 0
		if receipt, ok := queued[[2]string{item.Kind, item.ID}]; ok {
			state = "queued"
			if count, active := counts[receipt]; active && item.Kind == "album" {
				completed = count
				state = "syncing"
				if count == len(item.Tracks) {
					state = "publishing"
				}
			}
		}
		var sources []podSelectionSource
		if item.Kind == "album" {
			sources = podAlbumSources(item, desired, queue)
		}
		out[key] = append(out[key], selection{completed, item.ID, item.Name, item.Kind, item.Tracks, state, sources})
	}
	delivered, err := a.desiredSends(se, nil)
	if err != nil {
		verror(w, 503, "storage", "Could not read the last verified selections.")
		return
	}
	for _, item := range pending {
		if !item.Drop || item.Hidden {
			continue
		}
		status := "dropped"
		if item.Settled && item.WasDelivered {
			status = "removed"
		} else if slices.ContainsFunc(delivered, func(saved podSend) bool { return saved.Kind == "album" && saved.ID == item.ID }) {
			status = "removing"
		}
		out["albums"] = append(out["albums"], selection{0, item.ID, item.Name, item.Kind, item.Tracks, status, podAlbumSources(item, desired, queue)})
	}
	dataOut(w, 200, out)
}

// Explicit dock migration, never an implicit cross-player union. Keep the old
// destination intact and queue missing selections for real delivery to this pod.
func (a *apiV1) importLegacySends(w http.ResponseWriter, r *http.Request, se *session) {
	if se.PodID == "" || !a.legacyPodPaired(se) {
		verror(w, 403, "unavailable", "The original dock must belong to this account and library.")
		return
	}
	legacy := *se
	legacy.PodID = ""
	pending, err := a.podSendQueue(&legacy)
	if err != nil {
		verror(w, 503, "storage", "Cannot read original sends.")
		return
	}
	old, err := a.desiredSends(&legacy, pending)
	if err != nil {
		verror(w, 503, "storage", "Cannot read original selections.")
		return
	}
	pending, err = a.podSendQueue(se)
	if err != nil {
		verror(w, 503, "storage", "Cannot read player sends.")
		return
	}
	current, err := a.desiredSends(se, pending)
	if err != nil {
		verror(w, 503, "storage", "Cannot read player selections.")
		return
	}
	seen := map[[2]string]bool{}
	for _, item := range current {
		seen[[2]string{item.Kind, item.ID}] = true
	}
	for _, item := range old {
		if !seen[[2]string{item.Kind, item.ID}] {
			item.Receipt = randomID()
			pending = append(pending, item)
		}
	}
	a.savePodSends(w, se, pending)
}
