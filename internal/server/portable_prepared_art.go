package server

import (
	"context"
	"crypto/sha256"
	"os"
	"sort"
	"time"
)

func (a *apiV1) prepareSelectedCovers(ctx context.Context, se *session, m *preparedPodMusicRecord, profile string) error {
	coverIDs := map[string]bool{}
	for _, track := range m.Tracks {
		if id := textValue(track.Metadata["coverId"]); id != "" {
			coverIDs[id] = true
		}
	}
	ids := make([]string, 0, len(coverIDs))
	for id := range coverIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		pixels, err := a.loadPodCover(ctx, se, id)
		if err != nil {
			// Artwork remains optional. The dock can still use the live cover
			// route or tags embedded in the audio if preparation missed it.
			continue
		}
		suffix := ".rgb565"
		if profile == podMusicProfile {
			sum := sha256.Sum256(pixels)
			pixels = append(append([]byte("WART112\x00"), sum[:]...), pixels...)
			suffix = ".wart"
		}
		rep, ok := a.publishPreparedCover(se, pixels, suffix)
		if ok {
			m.CoverFiles[id] = rep.ID
			m.Covers[id] = podSyncAsset{id, "cover", rep.Bytes, rep.Hash}
		}
	}
	return nil
}

func (a *apiV1) publishPreparedCover(se *session, body []byte, suffix string) (podRepresentation, bool) {
	p := a.pod
	hash := digest(string(body))
	id := "cover-" + digest(a.libraryID(se)+":"+suffix+":"+hash)
	size := int64(len(body))
	a.mu.Lock()
	defer a.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if rep, ok := a.podPinLocked(id, a.now().Add(time.Hour)); ok {
		return rep, true
	}
	if !a.podReserveBytes(size) {
		return podRepresentation{}, false
	}
	defer p.reserved.Add(-size)
	file, err := os.CreateTemp(p.root, "cover-staging-")
	if err != nil {
		return podRepresentation{}, false
	}
	defer os.Remove(file.Name())
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return podRepresentation{}, false
	}
	rep := podRepresentation{ID: id, Suffix: suffix, Bytes: size, Hash: hash, Encoder: "cover-rgb565-v1",
		Used: a.now(), Pin: a.now().Add(time.Hour)}
	if err = os.Rename(file.Name(), p.path(id)); err == nil {
		err = syncDir(p.root)
	}
	if err == nil {
		err = a.put("pod-representation", id, "", rep)
	}
	if err != nil {
		_ = os.Remove(p.path(id))
		return podRepresentation{}, false
	}
	p.reps[id] = rep
	return rep, true
}
