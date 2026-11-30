package server

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"
)

type dockSyncReport struct {
	Run        string    `json:"run"`
	State      string    `json:"state"`
	Stage      string    `json:"stage"`
	Item       string    `json:"item,omitempty"`
	Message    string    `json:"message,omitempty"`
	StageDone  int64     `json:"stageDone"`
	StageTotal int64     `json:"stageTotal"`
	Done       int64     `json:"done"`
	Total      int64     `json:"total"`
	Free       *int64    `json:"freeBytes,omitempty"`
	Capacity   *int64    `json:"capacityBytes,omitempty"`
	Seen       time.Time `json:"observedAt"`
}

func (a *apiV1) recordDockSync(w http.ResponseWriter, r *http.Request, se *session) {
	var v dockSyncReport
	if decode(r, &v) != nil || !uuidKey.MatchString(v.Run) || len(v.Item) > 1024 || len(v.Message) > 320 || len(v.Stage) > 32 ||
		v.StageDone < 0 || v.StageDone > v.StageTotal || v.Done < 0 || v.Done > v.Total || v.Total > 1<<50 ||
		v.Free != nil && *v.Free < 0 || v.Capacity != nil && (*v.Capacity <= 0 || v.Free != nil && *v.Capacity < *v.Free) ||
		!slices.Contains([]string{"active", "failed", "ready", "ejected", "waiting"}, v.State) {
		verror(w, 422, "invalid", "Invalid sync activity report.")
		return
	}
	if v.State == "ready" && (v.Total == 0 || v.Done != v.Total) {
		verror(w, 422, "invalid", "A completed run needs a verified delivery receipt.")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	owner := accountID(se.User)
	var last dockSyncReport
	err := a.get("pod-sync-report", se.PodID, owner, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		verror(w, 503, "storage", "Could not read the last dock checkpoint.")
		return
	}
	if v.Run == last.Run {
		if v.State == "failed" || v.State == "ejected" {
			v.Stage, v.Item = last.Stage, last.Item
			v.StageDone, v.StageTotal, v.Done, v.Total = last.StageDone, last.StageTotal, last.Done, last.Total
		}
		if v.Done < last.Done || last.Total > 0 && v.Total != last.Total {
			verror(w, 409, "checkpoint_changed", "Sync checkpoint or work plan went backwards.")
			return
		}
	}
	v.Seen = a.now().UTC()
	if err = a.put("pod-sync-report", se.PodID, owner, v); err != nil {
		verror(w, 503, "storage", "Could not save sync progress.")
		return
	}
	w.WriteHeader(204)
}

type returnedBookmark struct {
	ID       string    `json:"id"`
	Track    string    `json:"trackId"`
	Title    string    `json:"title"`
	Position int64     `json:"positionMs"`
	Seen     time.Time `json:"observedAt"`
	Read     bool      `json:"read"`
}

func (a *apiV1) recordReturnedBookmark(w http.ResponseWriter, r *http.Request, se *session) {
	var bookmark returnedBookmark
	if decode(r, &bookmark) != nil || !validRevision(bookmark.ID) || bookmark.Track == "" ||
		len(bookmark.Track) > 512 || len(bookmark.Title) > 1024 || bookmark.Position < 0 || bookmark.Position > 1<<32-1 {
		verror(w, 422, "invalid", "Invalid returned bookmark.")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	owner := accountID(se.User)
	var previous returnedBookmark
	err := a.get("pod-returned", se.PodID, owner, &previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		verror(w, 503, "storage", "Could not read the last returned bookmark.")
		return
	}
	if previous.ID != bookmark.ID {
		bookmark.Seen = a.now().UTC()
		bookmark.Read = false
		if err = a.put("pod-returned", se.PodID, owner, bookmark); err != nil {
			verror(w, 503, "storage", "Could not save the returned bookmark.")
			return
		}
	}
	w.WriteHeader(204)
}

func (a *apiV1) acknowledgeReturned(w http.ResponseWriter, r *http.Request, se *session) {
	var input struct{ ID string }
	if se.PodID == "" || decode(r, &input) != nil || !validRevision(input.ID) {
		verror(w, 422, "invalid", "Select the player and bookmark.")
		return
	}
	owner := accountID(se.User)
	var mark returnedBookmark
	if err := a.get("pod-returned", se.PodID, owner, &mark); err != nil || mark.ID != input.ID {
		verror(w, 409, "checkpoint_changed", "A different bookmark is waiting.")
		return
	}
	mark.Read = true
	if err := a.put("pod-returned", se.PodID, owner, mark); err != nil {
		verror(w, 503, "storage", "Could not acknowledge the bookmark.")
		return
	}
	w.WriteHeader(204)
}
