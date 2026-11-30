package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

type podSyncManifest struct {
	Version       int               `json:"version"`
	Player        string            `json:"playerId"`
	Account       string            `json:"accountId"`
	Library       string            `json:"libraryId"`
	Profile       string            `json:"profile"`
	MusicRevision string            `json:"musicRevision"`
	Selections    []podSend         `json:"selections"`
	Pending       []podSend         `json:"pending,omitempty"`
	Radio         podRadioPlan      `json:"radio"`
	PreparedMusic *preparedPodMusic `json:"preparedMusic,omitempty"`
}

type podRadioPlan struct {
	Revision string         `json:"revision"`
	Bytes    int64          `json:"bytes"`
	Assets   []podSyncAsset `json:"assets"`
}

type podSyncAsset struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// The manifest describes the latest plan. The edition endpoint still issues
// the transfer lease and verifies the card's last published receipt.
func (a *apiV1) podManifest(w http.ResponseWriter, r *http.Request, se *session) {
	profile := r.URL.Query().Get("profile")
	if profile != "packed-x-v1" && profile != "wrover-v1" && profile != "mini-native-v1" {
		verror(w, 422, "unsupported", "Unsupported sync profile.")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	manifest, err := a.buildPodManifest(se, profile)
	if err != nil {
		verror(w, 503, "storage", "Cannot read the player sync plan.")
		return
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		verror(w, 503, "storage", "Cannot encode the player sync plan.")
		return
	}
	tag := "\"" + digest(string(raw)) + "\""
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	dataOut(w, 200, json.RawMessage(raw))
}

func (a *apiV1) buildPodManifest(se *session, profile string) (podSyncManifest, error) {
	m := podSyncManifest{Version: 1, Player: se.PodID, Account: accountID(se.User), Library: a.libraryID(se), Profile: profile}
	source, queue, err := a.dockBookmark(se)
	if err != nil {
		return m, err
	}
	pending, err := a.pendingPodSends(se)
	if err != nil {
		return m, err
	}
	desired, err := a.desiredSends(se, pending)
	if err != nil {
		return m, err
	}
	music, _ := queueRevisions(source, queue)
	m.MusicRevision = contentRevision(music, desired)
	m.Selections = desired
	// Transfer receipts remain part of the existing queue negotiation.
	for i := range m.Selections {
		m.Selections[i].Receipt = ""
	}
	if profile == "mini-native-v1" {
		m.Pending = pending
		var native preparedNightly
		err = a.get(nightlyNativeKind, nightlyKey(se.User, m.Library), m.Account, &native)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return m, err
		}
		m.Radio = podRadioPlan{Revision: native.Revision, Bytes: native.Bytes, Assets: []podSyncAsset{}}
		if prepared, ok := a.currentPreparedMusic(se, nativeMiniMusicProfile, true); ok {
			m.PreparedMusic = &prepared.preparedPodMusic
		}
		return m, nil
	}
	edition, err := a.readNightlyPack(se)
	if err != nil {
		return m, err
	}
	m.Radio = podRadioPlan{Revision: edition.Revision, Assets: []podSyncAsset{}}
	if profile == "packed-x-v1" {
		if prepared, ok := a.currentPreparedMusic(se, packedMusicProfile, true); ok {
			m.PreparedMusic = &prepared.preparedPodMusic
		}
		for _, clip := range edition.Stations {
			m.Radio.Assets = append(m.Radio.Assets, podSyncAsset{clip.File, "station", clip.Bytes, clip.SHA256})
			m.Radio.Bytes += clip.Bytes
		}
		return m, nil
	}
	if prepared, ok := a.currentPreparedMusic(se, podMusicProfile, true); ok {
		m.PreparedMusic = &prepared.preparedPodMusic
	}
	seen := map[string]bool{}
	for _, track := range edition.Manifest.Tracks {
		for _, segment := range track.Segments {
			if seen[segment.AssetID] {
				continue
			}
			seen[segment.AssetID] = true
			m.Radio.Assets = append(m.Radio.Assets, podSyncAsset{segment.AssetID, "recording-source", segment.Bytes, segment.Hash})
			m.Radio.Bytes += segment.Bytes
			if index, ok := edition.SeekIndexes[segment.Hash]; ok && !seen[index.ID] {
				m.Radio.Assets = append(m.Radio.Assets, index)
				m.Radio.Bytes += index.Bytes
				seen[index.ID] = true
			}
		}
	}
	return m, nil
}
