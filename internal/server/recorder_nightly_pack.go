package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const nightlyEditionKind = "nightly-edition"

type nightlyPackState struct {
	active   map[string]string
	retry    map[string]time.Time
	readers  map[string]int
	reserved atomic.Int64
	next     time.Time
}

type preparedNightly struct {
	Account       string                  `json:"accountId"`
	Library       string                  `json:"libraryId"`
	Schedule      string                  `json:"scheduleId"`
	Revision      string                  `json:"revision"`
	Manifest      recordingManifest       `json:"manifest"`
	Stations      []nightlyClip           `json:"stations"`
	SeekIndexes   map[string]podSyncAsset `json:"seekIndexes,omitempty"`
	Managed       bool                    `json:"managedCapture"`
	Bytes         int64                   `json:"bytes"`
	EncodeSeconds float64                 `json:"encodeSeconds"`
}

func (a *apiV1) nightlyPackRoot() string {
	return filepath.Join(a.s.cfg.DataDir, "recordings", "mini-editions")
}

func (a *apiV1) initNightlyPack() error {
	root := a.nightlyPackRoot()
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	artifacts, err := a.list(nightlyArtifactKind, "*")
	if err != nil {
		return err
	}
	registered := map[string]bool{}
	for _, raw := range artifacts {
		var edition preparedNightly
		if err := json.Unmarshal(raw, &edition); err != nil {
			return err
		}
		registered[edition.Revision] = true
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && (strings.HasPrefix(entry.Name(), ".prepare-") ||
			validRevision(entry.Name()) && !registered[entry.Name()]) {
			if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		}
	}
	a.nightlyPack = nightlyPackState{
		active: map[string]string{}, retry: map[string]time.Time{},
		readers: map[string]int{},
	}
	return nil
}

func playableRecording(j recordingJob) bool {
	return !j.Tombstone && j.ManifestRevision != "" && j.Bytes > 0 &&
		(j.State == "complete" || j.State == "partial") && j.StopReason != "explicit_override"
}

// Invoked under the scheduler lock. Expensive encoding and hashing run outside
// that lock and outlive browser and dock sessions.
func (a *apiV1) serviceNightlyPacks(rows []json.RawMessage) {
	pack := &a.nightlyPack
	now := a.now()
	if now.Before(pack.next) {
		return
	}
	pack.next = now.Add(15 * time.Second)
	a.retireNightlyPacks(now, rows)
	if !a.mediaEnabled {
		return
	}
	selected := map[string]string{}
	var legacy recordingManifest
	if a.nightly.ID != "" {
		_ = readPodFile(filepath.Join(a.s.cfg.DataDir, "recordings"), "overnight-pod.json", &legacy)
	}
	jobs := make([]recordingJob, 0, len(rows))
	for _, raw := range rows {
		var j recordingJob
		if json.Unmarshal(raw, &j) != nil || !playableRecording(j) {
			continue
		}
		key := nightlyKey(j.Username, j.Library)
		id, found := selected[key]
		if !found {
			id, _, _ = a.selectedNightly(j.Username, j.Library)
			selected[key] = id
		}
		if id != "" && j.ScheduleID == id {
			jobs = append(jobs, j)
		} else if j.ID == legacy.Session && id == a.nightly.ID && j.Username == a.nightly.Username && j.Library == a.nightly.Library {
			// Carry the exact edition already offered to the legacy dock.
			j.ScheduleID = id
			jobs = append(jobs, j)
		}
	}
	slices.SortFunc(jobs, func(left, right recordingJob) int { return right.Starts.Compare(left.Starts) })
	considered := map[string]bool{}
	for _, j := range jobs {
		key := nightlyKey(j.Username, j.Library)
		if considered[key] {
			continue
		}
		considered[key] = true
		owner := accountID(j.Username)
		var manifest recordingManifest
		if a.get("manifest", j.ID, owner, &manifest) != nil || manifest.Revision != j.ManifestRevision {
			continue
		}
		// Native publication uses finalized, seekable originals. It needs no
		// space reservation or wait for a station-length playback encode.
		if err := a.publishNativeNightly(key, j, manifest); err != nil {
			log.Printf("Publish native nightly: %v", err)
		}
		if len(pack.active) >= min(2, a.mediaCPUPlan().Cores) ||
			pack.active[key] != "" || now.Before(pack.retry[key]) {
			continue
		}
		var current preparedNightly
		err := a.get(nightlyEditionKind, key, owner, &current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) ||
			current.Revision != "" && !j.Starts.After(current.Manifest.Starts) {
			continue
		}
		a.startNightlyPack(key, j, manifest)
	}
}

func (a *apiV1) startNightlyPack(key string, j recordingJob, manifest recordingManifest) {
	if manifest.Duration <= 0 || manifest.Duration > int64(12*time.Hour/time.Millisecond) ||
		len(manifest.Tracks) == 0 || len(manifest.Tracks) > 6 {
		return
	}
	need := nightlyClipSize(manifest.Duration)*int64(len(manifest.Tracks)+1) + manifest.Duration*pcmBytesPerMS
	for _, track := range manifest.Tracks {
		need += int64(len(track.Segments)) * wfsMaximum
	}
	storage, err := a.storage()
	if err != nil || !diskReserveOK(a.s.cfg.DataDir, storage.Reserve+storage.Reserved+a.nightlyPack.reserved.Load()+need) {
		return
	}
	a.nightlyPack.active[key] = j.ID
	a.nightlyPack.reserved.Add(need)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		result, err := a.buildNightlyPack(a.ctx, key, j, manifest)
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.nightlyPack.active, key)
		a.nightlyPack.reserved.Add(-need)
		if err == nil && a.ctx.Err() == nil {
			err = a.commitNightlyPack(key, j, result)
		}
		if err != nil && a.ctx.Err() == nil {
			log.Printf("Prepare Mini nightly: %v", err)
			a.nightlyPack.retry[key] = a.now().Add(2 * time.Minute)
		} else {
			delete(a.nightlyPack.retry, key)
		}
	}()
}

func (a *apiV1) buildNightlyPack(ctx context.Context, key string, j recordingJob, m recordingManifest) (preparedNightly, error) {
	started := time.Now()
	revision := digest(key + "/" + j.ScheduleID + "/" + m.Session + "/" + m.Revision + "/" + nightlyFormat)
	edition := preparedNightly{
		Account: accountID(j.Username), Library: j.Library, Schedule: j.ScheduleID, Revision: revision,
		Manifest: m, Managed: j.Nightly || (nightlyID(j.ScheduleID) && strings.HasPrefix(j.ID, j.ScheduleID+"-")),
	}
	root := a.nightlyPackRoot()
	final := filepath.Join(root, revision)
	if data, err := os.ReadFile(filepath.Join(final, "edition.json")); err == nil {
		var saved preparedNightly
		if json.Unmarshal(data, &saved) == nil && saved.Revision == revision &&
			saved.Account == edition.Account && saved.Library == edition.Library && len(saved.Stations) > 0 &&
			slices.IndexFunc(saved.Stations, func(clip nightlyClip) bool {
				if filepath.Base(clip.File) != clip.File {
					return true
				}
				size, sum, err := podHash(filepath.Join(final, clip.File))
				return err != nil || clip.Bytes != size || clip.SHA256 != sum
			}) < 0 {
			return saved, nil
		}
		if err := os.RemoveAll(final); err != nil {
			return edition, err
		}
	}
	dir, err := os.MkdirTemp(root, ".prepare-")
	if err != nil {
		return edition, err
	}
	defer os.RemoveAll(dir)
	for _, t := range m.Tracks {
		if len(t.Segments) == 0 {
			continue
		}
		clip, err := encodeNightlyTrack(ctx, dir, filepath.Dir(root), m.Duration, t)
		if err != nil {
			return edition, err
		}
		edition.Stations = append(edition.Stations, clip)
		edition.Bytes += clip.Bytes
	}
	if len(edition.Stations) == 0 {
		return edition, errors.New("nightly has no playable station")
	}
	edition.SeekIndexes, err = prepareWroverIndexes(ctx, filepath.Dir(root), dir, m)
	if err != nil {
		return edition, err
	}
	edition.EncodeSeconds = time.Since(started).Seconds()
	body, err := json.Marshal(edition)
	if err == nil {
		err = writeDurable(filepath.Join(dir, "edition.json"), body)
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err == nil {
		err = os.Rename(dir, final)
	}
	if err == nil {
		err = syncDir(root)
	}
	return edition, err
}
