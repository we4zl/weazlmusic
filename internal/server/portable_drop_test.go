package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestNamedPlayerDropRetainsPlaylistAndIgnoresOldReceipt(t *testing.T) {
	h := setup(t)
	h.login("alice")
	creds := h.native("alice", "drops")
	a := h.app.Config.Handler.(*Server).v1
	status, raw, _ := h.vrequest("POST", "portable/devices", map[string]string{"name": "Mini"}, creds.Access, nil)
	if status != 200 {
		t.Fatal(status, string(raw))
	}
	paired := decodeData[struct {
		Key    string   `json:"pairingKey"`
		Device namedPod `json:"device"`
	}](t, raw)
	headers := map[string]string{"X-Weazl-Pod": paired.Device.ID}
	browser := func(method, path string, value any, expected int) []byte {
		code, raw, _ := h.vrequest(method, path, value, creds.Access, headers)
		if code != expected {
			t.Fatal(code, string(raw))
		}
		return raw
	}
	dock := func(method, path string, body any, expected int) []byte {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("X-Weazl-Pod-Key", paired.Key)
		w := httptest.NewRecorder()
		a.dockRequest(w, r)
		if w.Code != expected {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	alb := podSend{ID: "album", Kind: "album", Name: "Album", Tracks: []string{"kept", "sole"}}
	list := podSend{ID: "playlist", Kind: "playlist", Name: "Night drive", Tracks: []string{"kept"}}
	browser("POST", "portable/send", alb, 204)
	browser("POST", "portable/send", list, 204)
	type queue struct{ Sends, Selections []podSend }
	getQueue := func() queue { return decodeData[queue](t, dock("GET", "/queue?catalog=1&receipts=1", nil, 200)) }
	sent := getQueue()
	if len(sent.Sends) != 2 {
		t.Fatal(sent)
	}
	var oldReceipts []string
	for _, item := range sent.Sends {
		oldReceipts = append(oldReceipts, item.Receipt)
	}
	dock("POST", "/delivered", oldReceipts, 204)
	edit := func(action string) {
		browser("PATCH", "portable/library", map[string]string{"id": "album", "action": action}, 204)
	}
	edit("drop")
	pending := browser("GET", "portable/library", nil, 200)
	if !bytes.Contains(pending, []byte(`"status":"removing"`)) || !bytes.Contains(pending, []byte(`"sources":[{"name":"Night drive","tracks":["kept"]}]`)) {
		t.Fatal(string(pending))
	}
	dock("POST", "/delivered", oldReceipts, 204)
	after := getQueue()
	if len(after.Sends) != 1 || !after.Sends[0].Drop || len(after.Selections) != 1 || after.Selections[0].ID != list.ID {
		t.Fatal(after)
	}
	edit("undo")
	reconciled := getQueue()
	if len(reconciled.Selections) != 2 {
		t.Fatal(reconciled)
	}
	dock("POST", "/delivered", []string{after.Sends[0].Receipt}, 204)
	if len(getQueue().Selections) != 2 {
		t.Fatal("stale drop receipt removed a restored album")
	}
	edit("drop")
	after = getQueue()
	dock("POST", "/delivered", []string{after.Sends[0].Receipt}, 204)
	if len(getQueue().Selections) != 1 {
		t.Fatal("acknowledged removal did not keep just the playlist")
	}
	if removed := browser("GET", "portable/library", nil, 200); !bytes.Contains(removed, []byte(`"status":"removed"`)) {
		t.Fatal("acknowledged removal lost its Send again notice", string(removed))
	}
	edit("undo")
	edit("drop")
	cancelled := getQueue()
	dock("POST", "/delivered", []string{cancelled.Sends[0].Receipt}, 204)
	if dropped := browser("GET", "portable/library", nil, 200); !bytes.Contains(dropped, []byte(`"status":"dropped"`)) {
		t.Fatal("queue cancellation lost its Undo notice", string(dropped))
	}
	edit("undo")
	if len(getQueue().Selections) != 2 {
		t.Fatal("settled cancellation could not be undone")
	}
}
