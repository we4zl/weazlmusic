package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

func TestPracticePinsIsolationAndPersistence(t *testing.T) {
	h := setup(t)
	alice, bob := h.login("alice"), h.login("bob")
	const path = "/api/practice/pins"
	if code, _, _ := h.request("GET", path, nil, nil); code != 401 {
		t.Fatal(code)
	}
	load := func(method string, item any, cookie *http.Cookie) []practicePin {
		t.Helper()
		code, body, _ := h.request(method, path, item, cookie)
		var reply struct {
			Items []practicePin `json:"items"`
		}
		if code != 200 || json.Unmarshal(body, &reply) != nil {
			t.Fatalf("pins: %d %s", code, body)
		}
		return reply.Items
	}
	video := practicePin{Source: "youtube", ID: "SaeLKhRnkhQ", Title: "Video"}
	song := practicePin{Source: "library", ID: "SaeLKhRnkhQ", Title: "Library song"}
	load("PUT", video, alice)
	load("PUT", video, alice)
	p := load("PUT", song, alice)
	if len(p) != 2 || p[0].Source != "youtube" || p[1].Source != "library" {
		t.Fatalf("queue %v", p)
	}
	if len(load("GET", nil, bob)) != 0 || len(load("DELETE", video, bob)) != 0 {
		t.Fatal("shared pins")
	}
	if code, _, _ := h.request("PUT", path, practicePin{Source: "youtube", ID: "bad", Title: "oops"}, alice); code != 400 {
		t.Fatal("accepted invalid video", code)
	}
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "weazltunes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM records WHERE kind='practice-pins'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	p = load("DELETE", song, alice)
	if len(p) != 1 || p[0].Source != "youtube" {
		t.Fatal(p)
	}
	if len(load("DELETE", video, alice)) != 0 {
		t.Fatal("unpin failed")
	}
}
