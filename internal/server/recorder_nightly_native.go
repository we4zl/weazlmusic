package server

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const nightlyNativeKind = "nightly-native"
const nativeWindowMS = int64(30 * time.Minute / time.Millisecond)

type nativeWindow struct {
	Start int64 `json:"startMs"`
	End   int64 `json:"endMs"`
	// Assets are ordered by station and its original capture order.
	Assets []string `json:"assets"`
}

func nativeWindows(m recordingManifest) []nativeWindow {
	windows := make([]nativeWindow, 0, (m.Duration+nativeWindowMS-1)/nativeWindowMS)
	for start := int64(0); start < m.Duration; start += nativeWindowMS {
		window := nativeWindow{Start: start, End: min(start+nativeWindowMS, m.Duration), Assets: []string{}}
		seen := map[string]bool{}
		for _, track := range m.Tracks {
			for _, segment := range track.Segments {
				if segment.Start < window.End && segment.Start+segment.Duration > start && !seen[segment.AssetID] {
					seen[segment.AssetID] = true
					window.Assets = append(window.Assets, segment.AssetID)
				}
			}
		}
		windows = append(windows, window)
	}
	return windows
}

// The recorder already validates and hashes the immutable M4A when it
// finalizes each segment. Verify the finalized media is still present.
func (a *apiV1) publishNativeNightly(key string, job recordingJob, m recordingManifest) error {
	owner := accountID(job.Username)
	var current preparedNightly
	if err := a.get(nightlyNativeKind, key, owner, &current); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !m.Starts.After(current.Manifest.Starts) {
		return nil
	}
	if m.Duration <= 0 || m.Duration > int64(12*time.Hour/time.Millisecond) ||
		len(m.Tracks) == 0 || len(m.Tracks) > 6 || m.Bytes <= 0 {
		return errors.New("invalid native nightly timeline")
	}
	checked := map[string]bool{}
	for _, track := range m.Tracks {
		for _, segment := range track.Segments {
			if checked[segment.AssetID] {
				continue
			}
			if len(segment.AssetID) != 40 || filepath.Base(segment.AssetID) != segment.AssetID ||
				!validRevision(segment.Hash) || segment.Bytes <= 0 || segment.Duration <= 0 {
				return errors.New("invalid recording source")
			}
			if segment.Codec != "aac-lc" && segment.Codec != "mp3" && segment.Codec != "" {
				return errors.New("unsupported native recording codec")
			}
			info, err := os.Stat(filepath.Join(a.s.cfg.DataDir, "recordings", segment.filename()))
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() != segment.Bytes {
				return errors.New("recording source size changed")
			}
			checked[segment.AssetID] = true
		}
	}
	if len(checked) == 0 {
		return errors.New("native nightly contains no audio")
	}
	edition := preparedNightly{
		Account: owner, Library: job.Library, Schedule: job.ScheduleID, Manifest: m, Bytes: m.Bytes,
		Revision: digest(key + "/" + job.ScheduleID + "/" + m.Session + "/" + m.Revision + "/native-v1"),
		Managed:  job.Nightly,
	}
	return a.commitNightlyEdition(nightlyNativeKind, key, job, edition)
}

func (a *apiV1) nativeNightlyReceipt(w http.ResponseWriter, r *http.Request, se *session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	owner, library := accountID(se.User), a.libraryID(se)
	var edition preparedNightly
	err := a.get(nightlyNativeKind, nightlyKey(se.User, library), owner, &edition)
	if errors.Is(err, sql.ErrNoRows) {
		dataOut(w, 200, nil)
		return
	}
	if err != nil || edition.Account != owner || edition.Library != library {
		verror(w, 503, "storage", "Could not read the native nightly stash.")
		return
	}
	matched := r.URL.Query().Get("radio") == cardHash(edition.Revision)
	result := nightlyEditionSummary(edition)
	result["matched"] = matched
	if !matched {
		if err := a.pinNightly(edition, se.PodID); err != nil {
			verror(w, 503, "storage", "Could not lease the native nightly stash.")
			return
		}
		result["manifest"] = edition.Manifest
		result["windows"] = nativeWindows(edition.Manifest)
		result["leasedSource"] = true
	}
	dataOut(w, 200, result)
}
