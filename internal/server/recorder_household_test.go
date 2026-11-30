package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func TestHouseholdTwelveCaptures(t *testing.T) {
	tone, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "1", "-b:a", "128k", "-f", "mp3", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	active := map[string]bool{}
	peak := 0
	stream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		mu.Lock()
		active[r.URL.Path] = true
		peak = max(peak, len(active))
		mu.Unlock()
		defer func() { mu.Lock(); delete(active, r.URL.Path); mu.Unlock() }()
		beat := time.NewTicker(80 * time.Millisecond)
		defer beat.Stop()
		at := 0
		for {
			select {
			case <-r.Context().Done():
				return
			case <-beat.C:
				end := min(at+1280, len(tone))
				if _, err := w.Write(tone[at:end]); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				at = end % len(tone)
			}
		}
	}))
	defer stream.Close()
	h := setup(t)
	h.login("alice")
	h.app.Close()
	h.app.Config.Handler.(interface{ Close() }).Close()
	handler, err := New(Config{DataDir: h.dir, SegmentSeconds: 2,
		RadioClient: &http.Client{Transport: fixtureRadioTransport{stream.Client(), stream.URL}}},
		fstest.MapFS{"index.html": {Data: []byte("fixture")}})
	if err != nil {
		t.Fatal(err)
	}
	defer handler.(interface{ Close() }).Close()
	h.app = httptest.NewServer(handler)
	defer h.app.Close()
	type listener struct {
		token, schedule string
		ids             []string
	}
	listeners := []listener{}
	start := time.Now().UTC().Add(8 * time.Second).Truncate(time.Second)
	end := start.Add(14 * time.Second)
	for _, name := range []string{"alice", "bob"} {
		creds := h.native(name, "nightly household")
		var ids []string
		for i := range 6 {
			code, data, _ := h.vrequest("POST", "radio/stations", map[string]any{
				"name":      fmt.Sprintf("%s-%d", name, i),
				"streamURL": fmt.Sprintf("https://radio.fixture.invalid/%s/%d", name, i),
				"preset":    false,
			}, creds.Access, nil)
			if code != 201 {
				t.Fatal(code, string(data))
			}
			ids = append([]string{decodeData[nativeStation](t, data).ID}, ids...)
		}
		body := scheduleInput{Name: name, StationIDs: ids, Starts: start, Ends: end, Zone: "America/New_York", Rule: recurrence{Kind: "once"}}
		code, data, _ := h.vrequest("POST", "flight-recorder/schedules", body, creds.Access, nil)
		if code != 201 {
			t.Fatal(code, string(data))
		}
		listeners = append(listeners, listener{creds.Access, decodeData[recordingSchedule](t, data).ID, ids})
	}
	// The server owns the jobs. Neither initiating session remains signed in.
	for _, listener := range listeners {
		h.vrequest("POST", "auth/logout", nil, listener.token, nil)
	}
	deadline := end.Add(18 * time.Second)
	a := handler.(*Server).v1
	var missingTotal, missingMax int64
	var stationCount int
	for _, listener := range listeners {
		for time.Now().Before(deadline) {
			jobID := listener.schedule + "-" + itoa(start.Unix())
			var j recordingJob
			if a.get("job", jobID, "*", &j) == nil && finalState(j.State) {
				if !playableRecording(j) {
					t.Fatal("unplayable job", j.State)
				}
				for i, p := range j.Stations {
					if p.StationID != listener.ids[i] || len(p.Segments) == 0 {
						t.Fatalf("missing station or out of order: %+v", p)
					}
					missing := max(int64(0), j.Duration-p.Duration)
					missingTotal += missing
					missingMax = max(missingMax, missing)
					stationCount++
				}
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled jobs did not finish")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if peak != 12 {
		t.Fatalf("expected 12 simultaneous streams, saw %d", peak)
	}
	t.Logf("%d stations, %d simultaneous streams, %d ms total uncovered, %d ms max per station", stationCount, peak, missingTotal, missingMax)
}

func TestHouseholdNightlySelection(t *testing.T) {
	h := setup(t)
	h.login("alice")
	a := h.native("alice", "household A")
	b := h.native("bob", "household B")
	create := func(token, name string, window string, preference *bool) recordingSchedule {
		code, list, _ := h.vrequest("GET", "radio/stations", nil, token, nil)
		if code != 200 {
			t.Fatal(code)
		}
		stations := decodeData[[]nativeStation](t, list)
		body := map[string]any{"name": name, "stationIds": []string{stations[0].ID}, "timeZone": "America/New_York",
			"recurrence": recurrence{Kind: "daily", LocalStart: window, LocalEnd: "05:00"}}
		if preference != nil {
			body["nightly"] = *preference
		}
		code, data, _ := h.vrequest("POST", "flight-recorder/schedules", body, token, nil)
		if code != 201 {
			t.Fatal(code, string(data))
		}
		return decodeData[recordingSchedule](t, data)
	}
	other := create(b.Access, "Bob’s", "00:30", nil)
	first := create(a.Access, "Alice’s first", "00:30", nil)
	on := true
	next := create(a.Access, "Alice’s second", "00:40", &on)
	if !first.Nightly || !other.Nightly || !next.Nightly {
		t.Fatal("nightly defaults or reassignment failed")
	}
	code, data, _ := h.vrequest("GET", "flight-recorder/schedules/"+first.ID, nil, a.Access, nil)
	if code != 200 || decodeData[recordingSchedule](t, data).Nightly {
		t.Fatal("previous designation still active", code, string(data))
	}
	code, data, _ = h.vrequest("PATCH", "flight-recorder/schedules/"+next.ID, map[string]any{"name": "Alice’s revised"}, a.Access, map[string]string{"If-Match": etag(next.Version)})
	if code != 200 || !decodeData[recordingSchedule](t, data).Nightly {
		t.Fatal("omitted designation lost on PATCH", code, string(data))
	}
	code, data, _ = h.vrequest("GET", "flight-recorder/schedules", nil, b.Access, nil)
	if code != 200 || strings.Contains(string(data), next.ID) || !json.Valid(data) {
		t.Fatal("account isolation", code, string(data))
	}
}
