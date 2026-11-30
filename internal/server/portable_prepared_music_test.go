package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPreparedPlayerMusicSelectionAndRanges(t *testing.T) {
	t.Run("WROVER", func(t *testing.T) { checkPreparedPlayerMusic(t, podMusicProfile, "wrover-v1") })
	t.Run("PackedX", func(t *testing.T) { checkPreparedPlayerMusic(t, packedMusicProfile, "packed-x-v1") })
}

func checkPreparedPlayerMusic(t *testing.T, profile, planProfile string) {
	h := setup(t)
	jpeg, err := os.ReadFile("testdata/pod-cover-progressive.jpg")
	if err != nil {
		t.Fatal(err)
	}
	replacementStarted := make(chan struct{}, 1)
	fixtureDone := make(chan struct{})
	defer close(fixtureDone)
	var pauseReplacement atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getSong.view") && r.URL.Query().Get("id") == "0-1" &&
			pauseReplacement.CompareAndSwap(true, false) {
			replacementStarted <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-fixtureDone:
			}
			return
		}
		if strings.HasSuffix(r.URL.Path, "/getCoverArt.view") {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpeg)
			return
		}
		h.nav.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	h.upstream = upstream.URL
	h.login("alice")
	c := h.native("alice", "prepared music")
	pair := func(token string) (string, namedPod) {
		code, body, _ := h.vrequest("POST", "portable/devices", map[string]string{"name": "Fixture player"}, token, nil)
		if code != 200 {
			t.Fatal(code, string(body))
		}
		data := decodeData[struct {
			Player namedPod `json:"device"`
			Key    string   `json:"pairingKey"`
		}](t, body)
		return data.Key, data.Player
	}
	key, player := pair(c.Access)
	other, _ := pair(c.Access)
	a := h.app.Config.Handler.(*Server).v1
	request := func(method, path, key string, body any, headers map[string]string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("X-Weazl-Pod-Key", key)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		resp := httptest.NewRecorder()
		a.dockRequest(resp, r)
		return resp
	}
	if resp := request("PUT", "/sync-profile", key, map[string]string{"profile": profile}, nil); resp.Code != 204 {
		t.Fatal(resp.Code, resp.Body.String())
	}
	send := func(id string) {
		code, body, _ := h.vrequest("POST", "portable/send", podSend{
			Kind: "album", ID: "album", Name: "Selected", Tracks: []string{id},
		}, c.Access, map[string]string{"X-Weazl-Pod": player.ID})
		if code != 204 {
			t.Fatal(code, string(body))
		}
	}
	send("0-0")
	plan := "/sync-manifest?profile=" + planProfile
	deadline := time.Now().Add(10 * time.Second)
	var resp *httptest.ResponseRecorder
	var m podSyncManifest
	for time.Now().Before(deadline) {
		a.mu.Lock()
		a.pod.syncAfter = time.Time{}
		a.servicePodMusic(a.now())
		a.mu.Unlock()
		resp = request("GET", plan, key, nil, nil)
		m = decodeData[podSyncManifest](t, resp.Body.Bytes())
		if m.PreparedMusic != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m.PreparedMusic == nil || len(m.PreparedMusic.Tracks) != 1 {
		t.Fatal("selection did not prepare", m)
	}
	tag := resp.Header().Get("ETag")
	if r := request("GET", plan, key, nil, map[string]string{"If-None-Match": tag}); tag == "" || r.Code != 304 {
		t.Fatal("conditional plan failed", tag, r.Code)
	}
	path := "/prepared-music-asset?track=0-0&revision=" + m.PreparedMusic.Revision
	if r := request("GET", path, other, nil, nil); r.Code != 404 {
		t.Fatal("another player used selection representation", r.Code)
	}
	expected := m.PreparedMusic.Tracks["0-0"]
	if profile == packedMusicProfile && expected.Suffix != ".wav" {
		t.Fatal("packed profile modified an already compatible original", expected)
	}
	headers := map[string]string{"Range": "bytes=0-255", "If-Range": "\"" + expected.Hash + "\""}
	if r := request("GET", path, key, nil, headers); r.Code != http.StatusPartialContent || r.Body.Len() != 256 {
		t.Fatal("prepared range failed", r.Code, r.Body.Len())
	}
	if r := request("GET", path, key, nil, nil); int64(r.Body.Len()) != expected.Bytes || digest(r.Body.String()) != expected.Hash {
		t.Fatal("prepared bytes differ from plan", r.Code)
	}
	coverID := textValue(expected.Metadata["coverId"])
	cover, ok := m.PreparedMusic.Covers[coverID]
	if coverID == "" || !ok || cover.Role != "cover" {
		t.Fatal("cover was not prepared", coverID, cover)
	}
	coverPath := "/prepared-music-asset?cover=" + url.QueryEscape(coverID) + "&revision=" + m.PreparedMusic.Revision
	if r := request("GET", coverPath, other, nil, nil); r.Code != 404 {
		t.Fatal("another player could download artwork", r.Code)
	}
	r := request("GET", coverPath, key, nil, nil)
	if r.Code != 200 || int64(r.Body.Len()) != cover.Bytes || digest(r.Body.String()) != cover.SHA256 {
		t.Fatal("prepared artwork differs from the manifest", r.Code, r.Body.Len())
	}
	if profile == packedMusicProfile {
		if r.Body.Len() != podCoverBytes || r.Header().Get("X-Weazl-Cover-SHA256") != cover.SHA256 {
			t.Fatal("invalid packed player artwork")
		}
		verifyPreparedCatalog(t, a, key, other, request)
	} else {
		if body := r.Body.Bytes(); len(body) != 40+podCoverBytes || !bytes.HasPrefix(body, []byte("WART112\x00")) ||
			hex.EncodeToString(body[8:40]) != digest(string(body[40:])) {
			t.Fatal("invalid WROVER artwork")
		}
	}
	send("0-1")
	if r := request("GET", path, key, nil, nil); r.Code != 404 {
		t.Fatal("superseded selection still serves stale asset", r.Code)
	}
	// Cancel the work after the next build reaches its upstream request.
	// Startup must pick up the registered player's persisted selection without a dock.
	pauseReplacement.Store(true)
	a.mu.Lock()
	a.pod.syncAfter = time.Time{}
	a.servicePodMusic(a.now())
	a.mu.Unlock()
	select {
	case <-replacementStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("replacement build did not start")
	}
	h.restart()
	a = h.app.Config.Handler.(*Server).v1
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		var saved preparedPodMusicRecord
		err := a.get(podMusicRecord, player.ID, accountID(player.Username), &saved)
		if err != nil || saved.Tracks["0-1"].Hash == "" {
			continue
		}
		if len(saved.Tracks) != 1 || saved.Revision == m.PreparedMusic.Revision {
			t.Fatal("restart published the superseded selection", saved.Tracks)
		}
		newPath := "/prepared-music-asset?track=0-1&revision=" + saved.Revision
		r := request("GET", newPath, key, nil, nil)
		if r.Code != 200 || digest(r.Body.String()) != saved.Tracks["0-1"].Hash {
			t.Fatal("restart left the prepared replacement unavailable", r.Code)
		}
		t.Log("Background preparation recovered after restart and published only the current selection")
		return
	}
	t.Fatal("background preparation did not recover after restart")
}

func verifyPreparedCatalog(t *testing.T, a *apiV1, key, other string,
	request func(string, string, string, any, map[string]string) *httptest.ResponseRecorder) {
	t.Helper()
	r := request("GET", "/recent?receipts=1", key, nil, nil)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	info := decodeData[struct{ Revision string }](t, r.Body.Bytes())
	path := "/sync-catalog?recent=" + info.Revision
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		a.pod.catalogAfter = time.Time{}
		a.servicePodCatalog(a.now())
		a.mu.Unlock()
		r = request("GET", path, key, nil, nil)
		if r.Code == 200 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.Code != 200 {
		t.Fatal("catalog did not prepare", r.Code)
	}
	catalog := decodeData[podCatalog](t, r.Body.Bytes())
	if len(catalog.Rows) == 0 || len(catalog.Groups) == 0 || catalog.Recent != info.Revision {
		t.Fatal("invalid prepared catalog")
	}
	legacy := request("GET", "/api/v1/library/tracks?limit=200", key, nil, nil)
	tracks := decodeData[[]json.RawMessage](t, legacy.Body.Bytes())
	if !slices.EqualFunc(tracks, catalog.Rows, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		t.Fatal("prepared catalog reordered library tracks")
	}
	if r := request("GET", path, other, nil, nil); r.Code != 404 {
		t.Fatal("unregistered player could request prepared library", r.Code)
	}
	if r := request("GET", "/sync-catalog?recent=stale", key, nil, nil); r.Code != 404 {
		t.Fatal("stale recent revision accepted", r.Code)
	}
}
