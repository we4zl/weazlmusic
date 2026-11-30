package server

import (
	"net/http"
	"os"
)

func (a *apiV1) setPodMusicProfile(w http.ResponseWriter, r *http.Request, se *session, pod namedPod) {
	var request struct{ Profile string }
	if decode(r, &request) != nil || request.Profile != podMusicProfile &&
		request.Profile != packedMusicProfile && request.Profile != nativeMiniMusicProfile && request.Profile != "" {
		verror(w, 422, "unsupported", "Unsupported preparation profile.")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if request.Profile == "" {
		if _, err := a.db.Exec("DELETE FROM records WHERE kind=? AND id=? AND owner=?", podProfileRecord, pod.ID, accountID(se.User)); err != nil {
			verror(w, 503, "storage", "Cannot remove the player preparation profile.")
			return
		}
		w.WriteHeader(204)
		return
	}
	registration := podMusicRegistration{pod, request.Profile}
	var previous podMusicRegistration
	if a.get(podProfileRecord, pod.ID, accountID(se.User), &previous) == nil && previous == registration {
		w.WriteHeader(204)
		return
	}
	if err := a.put(podProfileRecord, pod.ID, accountID(se.User), registration); err != nil {
		verror(w, 503, "storage", "Cannot save the player preparation profile.")
		return
	}
	w.WriteHeader(204)
}

func (a *apiV1) currentPreparedMusic(se *session, profile string, pin bool) (preparedPodMusicRecord, bool) {
	var registered podMusicRegistration
	if err := a.get(podProfileRecord, se.PodID, accountID(se.User), &registered); err != nil ||
		registered.Profile == "" || (profile != "" && registered.Profile != profile) {
		return preparedPodMusicRecord{}, false
	}
	_, revision, err := a.podMusicSelection(se, registered.Profile)
	m, readErr := a.cachedPodMusic(se)
	return m, err == nil && readErr == nil && m.Selection == revision && (!pin || a.readyPodTracks(m, true))
}

func (a *apiV1) preparedMusicAsset(w http.ResponseWriter, r *http.Request, se *session) {
	a.mu.Lock()
	m, ready := a.currentPreparedMusic(se, "", false)
	var repID, sha string
	var size int64
	var found bool
	if id := r.URL.Query().Get("cover"); id != "" {
		cover, ok := m.Covers[id]
		repID, sha, size, found = m.CoverFiles[id], cover.SHA256, cover.Bytes, ok
	} else {
		id := r.URL.Query().Get("track")
		track, ok := m.Tracks[id]
		repID, sha, size, found = m.Representations[id], track.Hash, track.Bytes, ok
	}
	if !ready || !found || m.Revision != r.URL.Query().Get("revision") {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	p := a.pod
	p.mu.Lock()
	rep, ok := p.reps[repID]
	var file *os.File
	if ok && rep.Bytes == size && rep.Hash == sha {
		file, _ = os.Open(p.path(repID))
	}
	if file != nil {
		p.readers[repID]++
	}
	p.mu.Unlock()
	a.mu.Unlock()
	if file == nil {
		http.NotFound(w, r)
		return
	}
	defer func() {
		file.Close()
		p.mu.Lock()
		if p.readers[repID]--; p.readers[repID] == 0 {
			delete(p.readers, repID)
		}
		p.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", "\""+rep.Hash+"\"")
	if rep.Suffix == ".rgb565" {
		w.Header().Set("X-Weazl-Cover-SHA256", rep.Hash)
	}
	http.ServeContent(w, r, "asset"+rep.Suffix, rep.Used, file)
}

func (a *apiV1) checkPreparedMusic(w http.ResponseWriter, r *http.Request, se *session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m, ready := a.currentPreparedMusic(se, "", false)
	if !ready || m.Revision != r.URL.Query().Get("revision") {
		verror(w, 409, "revision_changed", "My War3z changed during the transfer.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
