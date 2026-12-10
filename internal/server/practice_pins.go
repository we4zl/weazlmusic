package server

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
)

type practicePin struct {
	Source  string `json:"source"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Artist  string `json:"artist,omitempty"`
	Cover   string `json:"coverArt,omitempty"`
	Library string `json:"library,omitempty"`
}

func (s *Server) practicePins(w http.ResponseWriter, r *http.Request, se *session) {
	a := s.v1
	owner := accountID(se.User)
	library := a.libraryID(se)
	var pin practicePin
	if r.Method != "GET" {
		if decode(r, &pin) != nil || (pin.Source != "library" && pin.Source != "youtube") || len(pin.ID) > 512 || strings.TrimSpace(pin.ID) == "" ||
			(pin.Source == "youtube" && !practiceVideoID.MatchString(pin.ID)) || len(pin.Title) > 2048 || len(pin.Artist) > 2048 || len(pin.Cover) > 512 ||
			(r.Method == "PUT" && strings.TrimSpace(pin.Title) == "") {
			fail(w, 400, "Invalid practice queue entry")
			return
		}
		pin.Library = ""
		if pin.Source == "library" {
			pin.Library = library
		} else {
			pin.Cover = ""
		}
	}
	// One encrypted record per account. Serialize read/modify/write so two tabs
	// pinning different songs cannot overwrite each other's picks.
	a.mu.Lock()
	defer a.mu.Unlock()
	var pins []practicePin
	if err := a.get("practice-pins", owner, owner, &pins); err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, 500, "Could not read the practice queue")
		return
	}
	if r.Method != "GET" {
		index := slices.IndexFunc(pins, func(p practicePin) bool { return p.Source == pin.Source && p.ID == pin.ID && p.Library == pin.Library })
		changed := false
		if r.Method == "PUT" && index < 0 {
			pins = append(pins, pin)
			changed = true
		}
		if r.Method == "DELETE" && index >= 0 {
			pins = slices.Delete(pins, index, index+1)
			changed = true
		}
		if changed && a.put("practice-pins", owner, owner, pins) != nil {
			fail(w, 503, "Could not save the practice queue")
			return
		}
	}
	visible := make([]practicePin, 0, len(pins))
	for _, p := range pins {
		if p.Source == "library" && p.Library != library {
			continue
		}
		p.Library = ""
		visible = append(visible, p)
	}
	jsonOut(w, 200, map[string]any{"items": visible})
}
