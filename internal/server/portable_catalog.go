package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"time"
)

const podCatalogKind = "pod-sync-catalog"
const podCatalogStampKind = "pod-sync-catalog-stamp"
const podCatalogRefresh = 20 * time.Minute
const podCatalogSizeLimit = 32 << 20

type podCatalog struct {
	Version int               `json:"version"`
	Account string            `json:"accountId"`
	Library string            `json:"libraryId"`
	Recent  string            `json:"recentRevision"`
	Rows    []json.RawMessage `json:"tracks"`
	Groups  [][]string        `json:"recentGroups"`
}

func podRecentRevision(raw json.RawMessage) (string, error) {
	var albums struct {
		Album []struct {
			ID, CoverArt, Changed string
			SongCount             int
		}
	}
	if err := json.Unmarshal(raw, &albums); err != nil {
		return "", err
	}
	summary, err := json.Marshal(albums)
	return digest(string(summary)), err
}

func catalogKey(owner, library string) string { return digest(owner + "/" + library) }

// A registered packed player warms one catalog per account and library. The
// scheduler is only responsible for admission; upstream reads run outside it.
func (a *apiV1) servicePodCatalog(now time.Time) {
	p := a.pod
	if p.catalogBusy || now.Before(p.catalogAfter) {
		return
	}
	p.catalogAfter = now.Add(30 * time.Second)
	rows, err := a.list(podProfileRecord, "*")
	if err != nil {
		return
	}
	for _, row := range rows {
		var registration podMusicRegistration
		if json.Unmarshal(row, &registration) != nil ||
			(registration.Profile != packedMusicProfile && registration.Profile != nativeMiniMusicProfile) {
			continue
		}
		owner := accountID(registration.Username)
		key := catalogKey(owner, registration.Library)
		if due, ok := p.catalogDue[key]; ok {
			if now.Before(due) {
				continue
			}
		} else {
			var checked time.Time
			if a.get(podCatalogStampKind, key, owner, &checked) == nil && now.Before(checked.Add(podCatalogRefresh)) {
				p.catalogDue[key] = checked.Add(podCatalogRefresh)
				continue
			}
		}
		var pod namedPod
		if a.get("named-pod", registration.ID, owner, &pod) != nil || pod.Library != registration.Library {
			continue
		}
		se, err := a.deviceIdentity(deviceSession{Username: pod.Username, AccessExpires: now.Add(5 * time.Minute)})
		if err != nil || se.ServerURL == "" || a.libraryID(se) != pod.Library {
			continue
		}
		p.catalogBusy = true
		a.wg.Add(1)
		go a.preparePodCatalog(se, key)
		break
	}
}

func (a *apiV1) preparePodCatalog(se *session, key string) {
	defer a.wg.Done()
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
	defer cancel()
	catalog, err := a.buildPodCatalog(ctx, se)
	if err == nil {
		err = a.savePodCatalog(key, catalog)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pod.catalogBusy = false
	if err != nil {
		a.pod.catalogDue[key] = a.now().Add(2 * time.Minute)
		if a.ctx.Err() == nil {
			log.Printf("Prepare player catalog: %v", err)
		}
		return
	}
	a.pod.catalogDue[key] = a.now().Add(podCatalogRefresh)
}

func (a *apiV1) savePodCatalog(key string, catalog podCatalog) error {
	raw, err := json.Marshal(catalog)
	if err != nil || len(raw) > podCatalogSizeLimit {
		return errors.New("player catalog exceeds the preparation budget")
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for kind, value := range map[string]any{podCatalogKind: json.RawMessage(raw), podCatalogStampKind: a.now()} {
		body, err := a.seal(value)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO records VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET body=excluded.body",
			kind, key, catalog.Account, body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *apiV1) buildPodCatalog(ctx context.Context, se *session) (podCatalog, error) {
	catalog := podCatalog{
		Version: 1, Account: accountID(se.User), Library: a.libraryID(se),
		Rows: []json.RawMessage{}, Groups: [][]string{},
	}
	recent := url.Values{"type": {"newest"}, "size": {"12"}}
	before, err := a.s.call(ctx, se, "getAlbumList2", recent)
	if err != nil {
		return catalog, err
	}
	expected, err := podRecentRevision(before["albumList2"])
	if err != nil {
		return catalog, err
	}
	type track struct {
		raw         json.RawMessage
		id, albumID string
	}
	rows := []track{}
	bytesUsed := 0
	for offset := 0; ; {
		out, err := a.s.call(ctx, se, "search3", url.Values{"query": {""}, "songCount": {"200"}, "songOffset": {itoa(int64(offset))},
			"albumCount": {"200"}, "albumOffset": {itoa(int64(offset))}, "artistCount": {"200"}, "artistOffset": {itoa(int64(offset))}})
		if err != nil {
			return catalog, err
		}
		batch := items(object(out["searchResult3"]), "song")
		for _, song := range batch {
			id := textValue(song["id"])
			if id == "" {
				continue
			}
			raw, err := json.Marshal(normalize("track", song))
			if err != nil {
				return catalog, err
			}
			bytesUsed += len(raw) + 1
			if bytesUsed > podCatalogSizeLimit-(1<<20) || len(rows) >= 100000 {
				return catalog, errors.New("player catalog exceeds the preparation budget")
			}
			rows = append(rows, track{raw, id, textValue(song["albumId"])})
		}
		if len(batch) < 200 {
			break
		}
		offset += len(batch)
		if offset > 100000 {
			return catalog, errors.New("upstream catalog exceeded the scan limit")
		}
	}
	// This is the same order as the paginated library route, with JSON
	// serialization performed once per row instead of once per comparison.
	slices.SortStableFunc(rows, func(a, b track) int { return bytes.Compare(a.raw, b.raw) })
	byAlbum := map[string][]string{}
	for _, row := range rows {
		catalog.Rows = append(catalog.Rows, row.raw)
		byAlbum[row.albumID] = append(byAlbum[row.albumID], row.id)
	}
	for offset := 0; offset <= 100000 && len(catalog.Groups) < 12; {
		size := 12
		if offset != 0 {
			size = 200
		}
		query := url.Values{"type": {"newest"}, "size": {itoa(int64(size))}}
		if offset != 0 {
			query.Set("offset", itoa(int64(offset)))
		}
		result, err := a.s.call(ctx, se, "getAlbumList2", query)
		if err != nil {
			return catalog, err
		}
		if offset == 0 {
			catalog.Recent, err = podRecentRevision(result["albumList2"])
			if err != nil {
				return catalog, err
			}
			if expected != catalog.Recent {
				return catalog, errors.New("recent albums changed during preparation")
			}
		}
		batch := items(object(result["albumList2"]), "album")
		for _, album := range batch {
			if group := byAlbum[textValue(album["id"])]; len(group) != 0 {
				catalog.Groups = append(catalog.Groups, group)
				if len(catalog.Groups) == 12 {
					break
				}
			}
		}
		if len(batch) < size {
			break
		}
		offset += len(batch)
	}
	return catalog, nil
}

func (a *apiV1) playerCatalog(w http.ResponseWriter, r *http.Request, se *session) {
	owner, library := accountID(se.User), a.libraryID(se)
	var registration podMusicRegistration
	if a.get(podProfileRecord, se.PodID, owner, &registration) != nil || registration.Profile != packedMusicProfile ||
		registration.Library != library {
		http.NotFound(w, r)
		return
	}
	key := catalogKey(owner, library)
	var checked time.Time
	var catalog podCatalog
	err := a.get(podCatalogStampKind, key, owner, &checked)
	if err == nil && a.now().Before(checked.Add(2*podCatalogRefresh)) {
		err = a.get(podCatalogKind, key, owner, &catalog)
		if err == nil && catalog.Version == 1 && catalog.Account == owner && catalog.Library == library &&
			catalog.Recent == r.URL.Query().Get("recent") {
			w.Header().Set("Cache-Control", "private, no-store")
			dataOut(w, 200, catalog)
			return
		}
	}
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		a.mu.Lock()
		// A mismatched recent revision should schedule a fresh snapshot.
		a.pod.catalogDue[key] = a.now()
		a.mu.Unlock()
	}
	http.NotFound(w, r)
}
