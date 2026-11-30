package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"time"
)

const podMusicProfile = "wrover-mp3-160-v1"
const podMusicRecord = "pod-prepared-music"
const podProfileRecord = "pod-dock-profile"

type podMusicRegistration struct {
	namedPod
	Profile string
}

type preparedPodMusic struct {
	Revision string                      `json:"revision"`
	Tracks   map[string]preparedPodTrack `json:"tracks"`
	Covers   map[string]podSyncAsset     `json:"covers,omitempty"`
}

type preparedPodTrack struct {
	Metadata map[string]any `json:"metadata"`
	Bytes    int64          `json:"bytes"`
	Suffix   string         `json:"suffix,omitempty"`
	Hash     string         `json:"sha256"`
}

// Persist representation handles inside the encrypted records database.
type preparedPodMusicRecord struct {
	preparedPodMusic
	Representations map[string]string
	CoverFiles      map[string]string
	Selection       string
	Checked         time.Time
}

func (a *apiV1) podMusicSelection(se *session, profile string) ([]podSend, string, error) {
	pending, err := a.pendingPodSends(se)
	if err != nil {
		return nil, "", err
	}
	desired, err := a.desiredSends(se, pending)
	if err != nil {
		return nil, "", err
	}
	// Delivery confirmation changes receipts, while the ordered content stays identical.
	for i := range desired {
		desired[i].Receipt = ""
	}
	body, err := json.Marshal(desired)
	return desired, digest(profile + "/" + string(body)), err
}

// Called from the existing scheduler. The player registration and selection
// are durable; a restart resumes an unfinished preparation automatically.
func (a *apiV1) servicePodMusic(now time.Time) {
	p := a.pod
	if p.syncPreparing || now.Before(p.syncAfter) || p.encoder == "" || a.podWorkers() == 0 {
		return
	}
	p.syncAfter = now.Add(30 * time.Second)
	rows, err := a.list(podProfileRecord, "*")
	if err != nil {
		return
	}
	for _, raw := range rows {
		var registered podMusicRegistration
		if json.Unmarshal(raw, &registered) != nil || now.Before(p.syncRetry[registered.ID]) {
			continue
		}
		var pod namedPod
		if a.get("named-pod", registered.ID, accountID(registered.Username), &pod) != nil || pod.Library != registered.Library {
			continue
		}
		se, err := a.deviceIdentity(deviceSession{Username: pod.Username, AccessExpires: now.Add(15 * time.Minute)})
		if err != nil || se.ServerURL == "" || a.libraryID(se) != pod.Library {
			continue
		}
		se.PodID = pod.ID
		se.ctx = a.ctx
		selections, rev, err := a.podMusicSelection(se, registered.Profile)
		if err != nil {
			continue
		}
		previous, err := a.cachedPodMusic(se)
		if err != nil || previous.Selection == rev && now.Sub(previous.Checked) < 12*time.Hour && a.readyPodTracks(previous, false) {
			continue
		}
		p.syncPreparing = true
		a.wg.Add(1)
		go a.prepareSelectedMusic(se, selections, rev, previous, registered.Profile)
		break
	}
}

func (a *apiV1) cachedPodMusic(se *session) (preparedPodMusicRecord, error) {
	var m preparedPodMusicRecord
	err := a.get(podMusicRecord, se.PodID, accountID(se.User), &m)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return m, err
}

func (a *apiV1) prepareSelectedMusic(se *session, selections []podSend, revision string, previous preparedPodMusicRecord, profile string) {
	defer a.wg.Done()
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	defer cancel()
	start := time.Now()
	m, err := a.buildSelectedMusic(ctx, se, selections, revision, previous, profile)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pod.syncPreparing = false
	if a.ctx.Err() != nil {
		return
	}
	var registration podMusicRegistration
	if a.get(podProfileRecord, se.PodID, accountID(se.User), &registration) != nil || registration.Profile != profile {
		return
	}
	_, current, stateErr := a.podMusicSelection(se, profile)
	if stateErr != nil || current != revision {
		return
	}
	if err == nil {
		err = a.put(podMusicRecord, se.PodID, accountID(se.User), m)
	}
	if err != nil {
		a.pod.syncRetry[se.PodID] = a.now().Add(2 * time.Minute)
		log.Printf("Prepare selected player music: %v", err)
		return
	}
	delete(a.pod.syncRetry, se.PodID)
	log.Printf("Prepared %d player music tracks (%s) in %.1f seconds", len(m.Tracks), profile, time.Since(start).Seconds())
}

func (a *apiV1) buildSelectedMusic(ctx context.Context, se *session, selections []podSend, rev string, previous preparedPodMusicRecord, profile string) (preparedPodMusicRecord, error) {
	m := preparedPodMusicRecord{
		preparedPodMusic: preparedPodMusic{Tracks: map[string]preparedPodTrack{}, Covers: map[string]podSyncAsset{}},
		Representations:  map[string]string{}, CoverFiles: map[string]string{}, Selection: rev, Checked: a.now(),
	}
	for _, selection := range selections {
		for _, id := range selection.Tracks {
			if _, found := m.Tracks[id]; found {
				continue
			}
			if err := ctx.Err(); err != nil {
				return m, err
			}
			a.mu.Lock()
			_, wanted, stateErr := a.podMusicSelection(se, profile)
			a.mu.Unlock()
			if stateErr != nil || wanted != rev {
				return m, errors.New("player music selection superseded")
			}
			if len(m.Tracks) == 16000 {
				return m, errors.New("selection exceeds the WROVER catalog limit")
			}
			out, err := a.s.call(ctx, se, "getSong", url.Values{"id": {id}})
			if err != nil || textValue(object(out["song"])["id"]) != id {
				return m, errors.New("selected track unavailable")
			}
			song := object(out["song"])
			meta := normalize("track", song)
			changed := textValue(song["changed"])
			if changed == "" {
				changed = textValue(song["updatedAt"])
			}
			if changed != "" {
				meta["mediaRevision"] = changed
				if old, ok := previous.Tracks[id]; ok && old.Metadata["mediaRevision"] == changed {
					a.pod.mu.Lock()
					rep, ok := a.podPinLocked(previous.Representations[id], a.now().Add(time.Hour))
					a.pod.mu.Unlock()
					if ok && rep.Hash == old.Hash && rep.Encoder == a.preparedProfileEncoder(profile) {
						old.Metadata = meta
						m.Representations[id], m.Tracks[id] = rep.ID, old
						continue
					}
				}
			}
			track, repID, err := a.prepareSelectedTrack(ctx, se, id, meta, profile)
			if err != nil {
				return m, err
			}
			m.Tracks[id], m.Representations[id] = track, repID
		}
	}
	if err := a.prepareSelectedCovers(ctx, se, &m, profile); err != nil {
		return m, err
	}
	// Include content as well as order, so a refresh cannot change the meaning
	// of an existing download URL or resume validator.
	body, err := json.Marshal(m.preparedPodMusic)
	if err != nil {
		return m, err
	}
	m.Revision = digest(m.Selection + "/" + string(body))
	return m, nil
}

func (a *apiV1) prepareSelectedTrack(ctx context.Context, se *session, id string, meta map[string]any, profile string) (preparedPodTrack, string, error) {
	p := a.pod
	a.mu.Lock()
	p.mu.Lock()
	// Leave one media slot for live preparation when a nightly pack is active.
	limit := max(0, a.podWorkers()-len(a.nightlyPack.active))
	admitted := ctx.Err() == nil && p.running < limit && a.podReserve()
	if admitted {
		p.running++
	}
	p.mu.Unlock()
	a.mu.Unlock()
	if !admitted {
		return preparedPodTrack{}, "", errors.New("music preparation capacity exhausted")
	}
	job := podPreparation{Kind: "trackDownload", Resource: id, Bitrate: 160}
	if profile == packedMusicProfile || profile == nativeMiniMusicProfile {
		job.PackedProfile = profile
	}
	rep, code := a.podBuild(ctx, se, job)
	p.mu.Lock()
	p.running--
	p.reserved.Add(-podReservation)
	p.mu.Unlock()
	if code != "" {
		return preparedPodTrack{}, "", errors.New(code)
	}
	return preparedPodTrack{Metadata: meta, Bytes: rep.Bytes, Hash: rep.Hash, Suffix: rep.Suffix}, rep.ID, nil
}

func (a *apiV1) readyPodTracks(m preparedPodMusicRecord, pin bool) bool {
	p := a.pod
	p.mu.Lock()
	defer p.mu.Unlock()
	now := a.now()
	window := now.Add(2 * time.Hour)
	updates := map[string]podRepresentation{}
	verify := func(id, hash string, size int64, suffix string) bool {
		rep, ok := p.reps[id]
		if !ok || rep.Hash != hash || rep.Bytes != size || suffix != "" && rep.Suffix != suffix {
			return false
		}
		if pin && !rep.Pin.After(window) {
			rep.Used, rep.Pin = now, now.Add(3*time.Hour)
			updates[id] = rep
		}
		return true
	}
	for id, track := range m.Tracks {
		if !verify(m.Representations[id], track.Hash, track.Bytes, track.Suffix) {
			return false
		}
	}
	for id, cover := range m.Covers {
		if !verify(m.CoverFiles[id], cover.SHA256, cover.Bytes, "") {
			return false
		}
	}
	if len(updates) == 0 {
		return true
	}
	// Publish all pins together to avoid a database fsync per prepared track.
	return a.commitPreparedPins(updates) == nil
}

func (a *apiV1) commitPreparedPins(updates map[string]podRepresentation) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, rep := range updates {
		body, err := a.seal(rep)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE records SET body=? WHERE kind='pod-representation' AND id=?", body, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for id, rep := range updates {
		a.pod.reps[id] = rep
	}
	return nil
}

func (a *apiV1) preparedProfileEncoder(profile string) string {
	if profile == packedMusicProfile || profile == nativeMiniMusicProfile {
		return digest(a.pod.encoder + ":" + profile)
	}
	return digest(a.pod.encoder + ":mp3-160-wrover-v1")
}
