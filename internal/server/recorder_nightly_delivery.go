package server

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const nightlyArtifactKind = "nightly-artifact"

func (a *apiV1) commitNightlyPack(key string, job recordingJob, edition preparedNightly) error {
	return a.commitNightlyEdition(nightlyEditionKind, key, job, edition)
}

func (a *apiV1) commitNightlyEdition(kind, key string, job recordingJob, edition preparedNightly) error {
	selected, _, err := a.selectedNightly(job.Username, job.Library)
	if err != nil || edition.Schedule != selected {
		return err
	}
	var latest recordingJob
	if err = a.get("job", job.ID, edition.Account, &latest); err != nil {
		return err
	}
	if !playableRecording(latest) || latest.ManifestRevision != edition.Manifest.Revision {
		return nil
	}
	newBody, err := a.seal(edition)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for bucket, id := range map[string]string{kind: key, nightlyArtifactKind: edition.Revision} {
		if _, err = tx.Exec("INSERT INTO records VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET body=excluded.body", bucket, id, edition.Account, newBody); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil && kind == nightlyEditionKind {
		log.Printf("Mini nightly prepared: %d station(s), %d bytes, %.1f seconds", len(edition.Stations), edition.Bytes, edition.EncodeSeconds)
	}
	return err
}

func (a *apiV1) retireNightlyPacks(now time.Time, jobs []json.RawMessage) {
	editions, err := a.list(nightlyEditionKind, "*")
	if err != nil {
		return
	}
	current := map[string]bool{}
	latest := map[[3]string]time.Time{}
	for _, raw := range editions {
		var edition preparedNightly
		if json.Unmarshal(raw, &edition) != nil {
			return
		}
		current[edition.Revision] = true
		latest[[3]string{edition.Account, edition.Library, edition.Schedule}] = edition.Manifest.Starts
	}
	native, err := a.list(nightlyNativeKind, "*")
	if err != nil {
		return
	}
	for _, raw := range native {
		var edition preparedNightly
		if json.Unmarshal(raw, &edition) != nil {
			return
		}
		current[edition.Revision] = true
		key := [3]string{edition.Account, edition.Library, edition.Schedule}
		if edition.Manifest.Starts.After(latest[key]) {
			latest[key] = edition.Manifest.Starts
		}
	}
	rows, err := a.list(nightlyArtifactKind, "*")
	if err != nil {
		return
	}
	var private recordingManifest
	_ = readPodFile(filepath.Join(a.s.cfg.DataDir, "recordings"), "overnight-pod.json", &private)
	protectedSources := map[string]bool{private.Session: true}
	for _, id := range a.nightlyPack.active {
		protectedSources[id] = true
	}
	active, err := a.activeNightlyTransfers(now)
	if err != nil {
		return
	}
	packs := make([]preparedNightly, 0, len(rows))
	for _, raw := range rows {
		var pack preparedNightly
		if json.Unmarshal(raw, &pack) != nil || !validRevision(pack.Revision) {
			return
		}
		packs = append(packs, pack)
		if current[pack.Revision] || active[pack.Revision] || a.nightlyPack.readers[pack.Revision] != 0 {
			protectedSources[pack.Manifest.Session] = true
		}
	}
	for _, old := range packs {
		if current[old.Revision] || active[old.Revision] || a.nightlyPack.readers[old.Revision] != 0 {
			continue
		}
		// The old Linux handoff may still reference raw AAC. Its own rollover
		// cleans that source once the replacement has been published.
		if old.Managed && !protectedSources[old.Manifest.Session] {
			var job recordingJob
			if err = a.get("job", old.Manifest.Session, old.Account, &job); err == nil {
				if err = a.purgeNightly(job); err != nil {
					continue
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				continue
			}
			protectedSources[old.Manifest.Session] = true
		}
		if err = os.RemoveAll(filepath.Join(a.nightlyPackRoot(), old.Revision)); err == nil {
			_, _ = a.db.Exec("DELETE FROM records WHERE kind=? AND id=? AND owner=?", nightlyArtifactKind, old.Revision, old.Account)
		}
	}
	for _, raw := range jobs {
		var job recordingJob
		if json.Unmarshal(raw, &job) != nil || !job.Nightly || nightlyID(job.ScheduleID) ||
			job.Tombstone || !finalState(job.State) || protectedSources[job.ID] {
			continue
		}
		replacement, ok := latest[[3]string{accountID(job.Username), job.Library, job.ScheduleID}]
		if ok && job.Starts.Before(replacement) {
			if err = a.purgeNightly(job); err != nil {
				log.Printf("Retire unprepared Mini nightly: %v", err)
			}
		}
	}
}

func validRevision(revision string) bool {
	decoded, err := hex.DecodeString(revision)
	return err == nil && len(decoded) == 32 && revision == hex.EncodeToString(decoded)
}

func (a *apiV1) readNightlyPack(se *session) (preparedNightly, error) {
	var edition preparedNightly
	err := a.get(nightlyEditionKind, nightlyKey(se.User, a.libraryID(se)), accountID(se.User), &edition)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return edition, err
}

func nightlyEditionSummary(edition preparedNightly) map[string]any {
	names := make([]string, 0, len(edition.Stations))
	for _, clip := range edition.Stations {
		if len(clip.Identity) >= 3 {
			if name, ok := clip.Identity[2].(string); ok {
				names = append(names, name)
			}
		}
	}
	return map[string]any{
		"revision": edition.Revision, "hash": cardHash(edition.Revision), "sessionId": edition.Manifest.Session,
		"name": edition.Manifest.Name, "startsAt": edition.Manifest.Starts,
		"stationNames": names, "stations": len(names),
	}
}

func (a *apiV1) preparedNightlyReceipt(w http.ResponseWriter, r *http.Request, se *session) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	current, err := a.readNightlyPack(se)
	if err != nil {
		verror(w, 503, "storage", "Could not read the prepared nightly stash.")
		return true
	}
	if current.Revision == "" {
		return false
	}
	matched := r.URL.Query().Get("radio") == cardHash(current.Revision)
	info := map[string]any{
		"revision": current.Revision, "matched": matched, "name": current.Manifest.Name,
		"accountId": current.Account, "libraryId": current.Library, "startsAt": current.Manifest.Starts,
	}
	if !matched {
		if r.URL.Query().Get("source") == "1" {
			info["manifest"] = current.Manifest
			info["leasedSource"] = true
			info["seekIndexes"] = current.SeekIndexes
		} else {
			info["prepared"] = current
		}
		if err := a.pinNightly(current, se.PodID); err != nil {
			verror(w, 503, "storage", "Could not lease the prepared nightly stash.")
			return true
		}
	}
	dataOut(w, 200, info)
	return true
}

func (a *apiV1) nightlyClipRequest(w http.ResponseWriter, r *http.Request, se *session) {
	a.nightlyMediaRequest(w, r, se, false)
}

func (a *apiV1) nightlyMediaRequest(w http.ResponseWriter, r *http.Request, se *session, source bool) {
	revision := r.URL.Query().Get("revision")
	if !validRevision(revision) {
		http.NotFound(w, r)
		return
	}
	a.mu.Lock()
	var ed preparedNightly
	err := a.get(nightlyArtifactKind, revision, accountID(se.User), &ed)
	if err != nil || ed.Library != a.libraryID(se) || !a.nightlyTransferActive(ed, se.PodID) {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if r.Method == "POST" {
		err := a.releaseNightly(ed.Account, revision, se.PodID)
		a.mu.Unlock()
		if err != nil {
			verror(w, 503, "storage", "Could not release the prepared nightly stash.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	file := r.URL.Query().Get("file")
	path, checksum, contentType := "", "", "application/octet-stream"
	if filepath.Base(file) == file {
		if source {
			for _, idx := range ed.SeekIndexes {
				if file == idx.ID {
					path = filepath.Join(a.nightlyPackRoot(), revision, file)
					checksum = idx.SHA256
					break
				}
			}
			for _, track := range ed.Manifest.Tracks {
				for _, segment := range track.Segments {
					if file != "" && segment.AssetID == file {
						path = filepath.Join(a.s.cfg.DataDir, "recordings", segment.filename())
						checksum = segment.Hash
						if segment.ContentType != "" {
							contentType = segment.ContentType
						}
					}
				}
			}
		} else if idx := slices.IndexFunc(ed.Stations, func(clip nightlyClip) bool { return clip.File == file }); idx >= 0 {
			path = filepath.Join(a.nightlyPackRoot(), revision, file)
			checksum = ed.Stations[idx].SHA256
		}
	}
	if path == "" || !validRevision(checksum) {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	fd, err := os.Open(path)
	if err != nil {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if err = a.pinNightly(ed, se.PodID); err != nil {
		fd.Close()
		a.mu.Unlock()
		verror(w, 503, "storage", "Could not renew the prepared nightly stash.")
		return
	}
	a.nightlyPack.readers[revision]++
	a.mu.Unlock()
	defer func() {
		fd.Close()
		a.mu.Lock()
		if a.nightlyPack.readers[revision]--; a.nightlyPack.readers[revision] == 0 {
			delete(a.nightlyPack.readers, revision)
		}
		a.mu.Unlock()
	}()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("ETag", `"`+checksum+`"`)
	http.ServeContent(w, r, file, ed.Manifest.Starts, fd)
}
