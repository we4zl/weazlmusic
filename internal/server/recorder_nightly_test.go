package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOvernightRollover(t *testing.T) {
	h := setup(t)
	a := h.app.Config.Handler.(*Server).v1
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Date(2026, 11, 24, 7, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	se := &session{User: "alice"}
	owner := accountID(se.User)
	stations := []nativeStation{{ID: "one", Name: "One", URL: "https://radio.example/one", Preset: true}}
	seed := a.makeJob("seed", "", scheduleInput{Name: "explicit", Starts: now.Add(-96 * time.Hour), Ends: now.Add(-92 * time.Hour)}, se, stations)
	if err := a.put("stations", "station-set", owner, stationCollection{Stations: stations}); err != nil {
		t.Fatal(err)
	}
	if err := a.put("job", seed.ID, owner, seed); err != nil {
		t.Fatal(err)
	}
	a.s.cfg.NightlySourceJob = seed.ID
	if err := a.configureNightly(seed.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.configureNightly(seed.ID); err != nil {
		t.Fatal(err)
	}
	s := a.nightly
	loc, _ := time.LoadLocation("America/New_York")
	if s.NextStarts.In(loc).Format("15:04") != "00:30" || s.NextEnds.In(loc).Format("15:04") != "05:00" || len(s.Snapshots) != 1 {
		t.Fatal(s)
	}
	if !a.capacity(scheduleInput{Starts: s.NextStarts, Ends: s.NextEnds}, 6, "") {
		t.Fatal("nightly blocked an explicit reservation")
	}
	makeDone := func(id, schedule string, age time.Duration) recordingJob {
		j := a.makeJob(id, schedule, scheduleInput{Name: id, Starts: now.Add(-age), Ends: now.Add(-age + time.Hour)}, se, stations)
		asset := digest(id)[:40]
		data := []byte{1, 2, 3}
		if err := os.WriteFile(filepath.Join(a.s.cfg.DataDir, "recordings", asset+".m4a"), data, 0600); err != nil {
			t.Fatal(err)
		}
		j.Stations[0].Segments = []recordingSegment{{ID: asset, AssetID: asset, Duration: 1000, Bytes: 3, Hash: digest("abc")}}
		if err := a.put("asset", asset, owner, assetRecord{ID: asset, Session: j.ID, Path: asset + ".m4a", Bytes: 3}); err != nil {
			t.Fatal(err)
		}
		if err := a.put("job", id, owner, j); err != nil {
			t.Fatal(err)
		}
		a.finalize(&j)
		return j
	}
	seed = makeDone(seed.ID, "", 96*time.Hour)
	manualDone := makeDone("manual", "", 80*time.Hour)
	sweep := func() {
		rows, err := a.list("job", "*")
		if err != nil {
			t.Fatal(err)
		}
		a.nextNightlySweep = time.Time{}
		a.serviceNightly(rows)
		a.cleanupRecordingGarbage(999)
	}
	manifest := func() recordingManifest {
		var m recordingManifest
		b, e := os.ReadFile(filepath.Join(a.s.cfg.DataDir, "recordings", "overnight-pod.json"))
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, &m); e != nil {
			t.Fatal(e)
		}
		return m
	}
	sweep()
	if manifest().Session != seed.ID {
		t.Fatal("nightly source was not published as the initial fallback")
	}
	first := makeDone("night1", s.ID, 72*time.Hour)
	sweep()
	var got recordingJob
	if a.get("job", first.ID, owner, &got) != nil {
		t.Fatal("last playable was expired after 24 hours")
	}
	fail := a.makeJob("failed-night", s.ID, scheduleInput{Starts: now.Add(-48 * time.Hour), Ends: now.Add(-44 * time.Hour)}, se, stations)
	if err := a.put("job", fail.ID, owner, fail); err != nil {
		t.Fatal(err)
	}
	a.finalize(&fail)
	sweep()
	if manifest().Session != first.ID {
		t.Fatal("failed night replaced the dial")
	}
	manualNewer := makeDone("manual-newer", "", 25*time.Hour)
	daytime := makeDone("explicit-daytime", "scheduled-daytime", 38*time.Hour)
	sweep()
	if manifest().Session != first.ID {
		t.Fatal("an unrelated recording replaced the nightly edition")
	}
	next := makeDone("night2", s.ID, 24*time.Hour)
	sweep()
	if manifest().Session != next.ID {
		t.Fatal("next playable nightly edition was not published")
	}
	for _, j := range []recordingJob{first, fail} {
		if a.get("job", j.ID, owner, &got) == nil {
			t.Fatal("old automatic session still exists", j.ID)
		}
	}
	if _, e := os.Stat(filepath.Join(a.s.cfg.DataDir, "recordings", first.Stations[0].Segments[0].AssetID+".m4a")); !os.IsNotExist(e) {
		t.Fatal("old bytes survived", e)
	}
	override := makeDone("explicit-replacement", "scheduled-override", 0)
	sweep()
	if manifest().Session != override.ID {
		t.Fatal("explicit recording unavailable for sync")
	}
	if a.get("job", next.ID, owner, &got) == nil {
		t.Fatal("overridden automatic session still exists")
	}
	for _, j := range []recordingJob{seed, manualDone, manualNewer, daytime, override} {
		if a.get("job", j.ID, owner, &got) != nil {
			t.Fatal("removed explicit session")
		}
	}
	// Admitted schedules may overlap, including the migrated automatic job.
	start := now.Add(24 * time.Hour)
	active := a.makeJob(s.ID+"-active", s.ID, scheduleInput{Starts: start, Ends: start.Add(time.Hour)}, se, stations)
	active.State = "recording"
	manual := a.makeJob("manual-now", "", scheduleInput{Starts: start, Ends: active.Ends}, se, stations)
	_ = a.put("job", active.ID, owner, active)
	_ = a.put("job", manual.ID, owner, manual)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.active[active.ID] = cancel
	defer delete(a.active, active.ID)
	sweep()
	if ctx.Err() != nil || a.get("job", active.ID, owner, &got) != nil || got.State != "recording" {
		t.Fatal("record-now preempted the nightly capture")
	}
	manual.ScheduleID = "scheduled-now"
	if err := a.put("job", manual.ID, owner, manual); err != nil {
		t.Fatal(err)
	}
	sweep()
	if ctx.Err() != nil || a.get("job", active.ID, owner, &got) != nil || got.State != "recording" {
		t.Fatal("schedule incorrectly preempted the nightly capture")
	}
}

func TestOvernightCaptureStorage(t *testing.T) {
	h := setup(t)
	a := h.app.Config.Handler.(*Server).v1
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	se := &session{User: "alice"}
	in := scheduleInput{Starts: now, Ends: now.Add(time.Hour)}
	stations := []nativeStation{{ID: "one"}, {ID: "two"}}
	auto := a.makeJob("nightly", nightlyPrefix+"test", in, se, stations)
	explicit := a.makeJob("explicit", "scheduled", in, se, stations)
	limit := explicit.Reserved / int64(len(stations))
	if auto.Reserved != 0 || !a.recordingSegmentFits(auto, 0, limit) || a.recordingSegmentFits(auto, limit, 1) {
		t.Fatal("nightly storage should allow segments within its per-station limit without reserving space")
	}
	if err := a.put("job", explicit.ID, accountID(se.User), explicit); err != nil {
		t.Fatal(err)
	}
	a.s.cfg.AccountBudgetBytes = explicit.Reserved
	if a.recordingSegmentFits(auto, 0, 1) || !a.recordingSegmentFits(explicit, 0, 1) {
		t.Fatal("nightly capture must leave the account's explicit reservation available")
	}
	a.s.cfg.AccountBudgetBytes = explicit.Reserved + limit
	a.s.cfg.CaptureBudgetBytes = explicit.Reserved
	if a.recordingSegmentFits(auto, 0, 1) || !a.recordingSegmentFits(explicit, 0, 1) {
		t.Fatal("nightly capture must leave the server's explicit reservation available")
	}
}
