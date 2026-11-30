package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestPodLibrarySeparatesKindsAndRetainsDelivery(t *testing.T) {
	h := setup(t)
	h.login("alice")
	h.login("bob")
	alice, bob := h.native("alice", "web"), h.native("bob", "web")
	type registration struct {
		Device     namedPod
		PairingKey string
	}
	code, body, _ := h.vrequest("POST", "portable/devices", map[string]string{"name": "H2"}, alice.Access, nil)
	if code != 200 {
		t.Fatal(code, string(body))
	}
	pod := decodeData[registration](t, body)
	header := map[string]string{"X-Weazl-Pod": pod.Device.ID}
	items := []podSend{{Kind: "album", ID: "same", Name: "Album", Tracks: []string{"a", "b"}},
		{Kind: "playlist", ID: "same", Name: "Mix", Tracks: []string{"b", "a", "b"}},
		{Kind: "track", ID: "a", Name: "Single", Tracks: []string{"a"}}}
	for _, item := range items {
		if code, body, _ = h.vrequest("POST", "portable/send", item, alice.Access, header); code != 204 {
			t.Fatal(code, string(body))
		}
	}
	type entry struct {
		ID, Name, Kind, Status string
		Completed              int
		Tracks                 []string
	}
	read := func() map[string][]entry {
		t.Helper()
		code, body, _ := h.vrequest("GET", "portable/library", nil, alice.Access, header)
		if code != 200 {
			t.Fatal(code, string(body))
		}
		return decodeData[map[string][]entry](t, body)
	}
	out := read()
	for _, key := range []string{"albums", "playlists", "tracks"} {
		if len(out[key]) != 1 || out[key][0].Status != "queued" {
			t.Fatal(out)
		}
	}
	if len(out["playlists"][0].Tracks) != 3 || out["playlists"][0].Tracks[2] != "b" {
		t.Fatal(out)
	}
	if code, _, _ := h.vrequest("GET", "portable/library", nil, bob.Access, header); code != 404 {
		t.Fatal("cross-account access", code)
	}
	code, body, _ = h.vrequest("POST", "portable/devices", map[string]string{"name": "Other"}, alice.Access, nil)
	other := decodeData[registration](t, body)
	code, body, _ = h.vrequest("GET", "portable/library", nil, alice.Access, map[string]string{"X-Weazl-Pod": other.Device.ID})
	if code != 200 || len(decodeData[map[string][]entry](t, body)["albums"]) != 0 {
		t.Fatal("cross-pod leak")
	}
	a := h.app.Config.Handler.(*Server).v1
	dock := func(method, path string, data any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(data)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("X-Weazl-Pod-Key", pod.PairingKey)
		w := httptest.NewRecorder()
		a.dockRequest(w, r)
		return w
	}
	pending := decodeData[struct{ Sends []podSend }](t, dock("GET", "/queue", nil).Body.Bytes()).Sends
	var receipts []string
	for _, item := range pending {
		receipts = append(receipts, item.Receipt)
	}
	report := func(n int, status int) {
		t.Helper()
		w := dock("PUT", "/album-progress", map[string]any{"receipt": receipts[0], "completed": n})
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	report(0, 204)
	report(1, 204)
	report(3, 422)
	if album := read()["albums"][0]; album.Status != "syncing" || album.Completed != 1 {
		t.Fatal(album)
	}
	report(2, 204)
	if album := read()["albums"][0]; album.Status != "publishing" || album.Completed != 2 {
		t.Fatal(album)
	}
	if w := dock("POST", "/delivered", receipts[:1]); w.Code != 204 {
		t.Fatal(w.Code)
	}
	report(1, 204)
	if out := read(); out["albums"][0].Status != "delivered" || out["playlists"][0].Status != "queued" {
		t.Fatal(out)
	}
	if w := dock("POST", "/delivered", receipts); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	h.restart()
	out = read()
	for _, key := range []string{"albums", "playlists", "tracks"} {
		if len(out[key]) != 1 || out[key][0].Status != "delivered" {
			t.Fatal(out)
		}
	}
	items[1].Tracks = []string{"c", "c"}
	if code, _, _ = h.vrequest("POST", "portable/send", items[1], alice.Access, header); code != 204 {
		t.Fatal(code)
	}
	out = read()
	if out["albums"][0].Status != "delivered" || len(out["playlists"]) != 1 || out["playlists"][0].Status != "queued" || out["playlists"][0].Tracks[0] != "c" {
		t.Fatal(out)
	}
}

func TestImportLegacySendsIsExplicitScopedAndIdempotent(t *testing.T) {
	h := setup(t)
	h.login("alice")
	h.login("bob")
	alice := h.native("alice", "web")
	a := h.app.Config.Handler.(*Server).v1
	a.nightly = recordingSchedule{ID: "pod", Username: "alice", Library: alice.Library}
	type registration struct {
		Device     namedPod
		PairingKey string
	}
	_, body, _ := h.vrequest("POST", "portable/devices", map[string]string{"name": "H2"}, alice.Access, nil)
	pod := decodeData[registration](t, body)
	item := podSend{Kind: "album", ID: "old", Name: "Previously sent", Tracks: []string{"t"}}
	if code, _, _ := h.vrequest("POST", "portable/send", item, alice.Access, nil); code != 204 {
		t.Fatal(code)
	}
	call := func(key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/import-legacy-sends", nil)
		r.Header.Set("X-Weazl-Pod-Key", key)
		w := httptest.NewRecorder()
		a.dockRequest(w, r)
		return w
	}
	if w := call(""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for i := 0; i < 2; i++ {
		if w := call(pod.PairingKey); w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	_, body, _ = h.vrequest("GET", "portable/library", nil, alice.Access, map[string]string{"X-Weazl-Pod": pod.Device.ID})
	out := decodeData[map[string][]map[string]any](t, body)
	if len(out["albums"]) != 1 || out["albums"][0]["status"] != "queued" {
		t.Fatal(out)
	}
	_, body, _ = h.vrequest("GET", "portable/library", nil, alice.Access, nil)
	if len(decodeData[map[string][]map[string]any](t, body)["albums"]) != 1 {
		t.Fatal("original lost")
	}
	// Existing target replacement wins over older original-dock content.
	item.Tracks = []string{"new"}
	h.vrequest("POST", "portable/send", item, alice.Access, map[string]string{"X-Weazl-Pod": pod.Device.ID})
	call(pod.PairingKey)
	_, body, _ = h.vrequest("GET", "portable/library", nil, alice.Access, map[string]string{"X-Weazl-Pod": pod.Device.ID})
	if !bytes.Contains(body, []byte(`"new"`)) {
		t.Fatal(string(body))
	}
	a.nightly.Username = "bob"
	if w := call(pod.PairingKey); w.Code != 403 {
		t.Fatal("cross-account import", w.Code)
	}
	a.nightly.Username = "alice"
	a.nightly.Library = "different"
	if w := call(pod.PairingKey); w.Code != 403 {
		t.Fatal("cross-library import", w.Code)
	}
}
