package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestNightlyPreparedRolloverAndPairedAccess(t *testing.T) {
	h := setup(t)
	h.login("alice")
	a := h.app.Config.Handler.(*Server).v1
	pod := func(user string) (string, namedPod) {
		c := h.native(user, "prepared nightly")
		status, body, _ := h.vrequest("POST", "portable/devices", map[string]string{"name": user + " Mini"}, c.Access, nil)
		if status != 200 {
			t.Fatal(status, string(body))
		}
		d := decodeData[struct {
			Device namedPod `json:"device"`
			Key    string   `json:"pairingKey"`
		}](t, body)
		return d.Key, d.Device
	}
	aliceKey, alice := pod("alice")
	bobKey, bob := pod("bob")
	request := func(method, path, key, byteRange string) (int, []byte) {
		r, err := http.NewRequest(method, h.app.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Weazl-Pod-Key", key)
		r.Header.Set("X-Weazl-Request", "1")
		if byteRange != "" {
			r.Header.Set("Range", byteRange)
		}
		resp, err := h.app.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body
	}
	source := filepath.Join(a.s.cfg.DataDir, "recordings", "sample.m4a")
	if output, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i",
		"sine=frequency=660:sample_rate=44100", "-t", "2", "-ac", "2", "-use_editlist", "0", "-c:a", "aac", source).CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	size, sum, err := podHash(source)
	if err != nil {
		t.Fatal(err)
	}
	owner, library := accountID(alice.Username), alice.Library
	key := nightlyKey(alice.Username, library)
	if err := a.put(nightlySelectionKind, key, owner, "morning"); err != nil {
		t.Fatal(err)
	}
	start := a.now().Add(-48 * time.Hour)
	audio, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	buildFor := func(player namedPod, id string, starts time.Time) preparedNightly {
		owner := accountID(player.Username)
		key := nightlyKey(player.Username, player.Library)
		asset := "sample-" + id
		if err := os.WriteFile(filepath.Join(filepath.Dir(source), asset+".m4a"), audio, 0600); err != nil {
			t.Fatal(err)
		}
		job := recordingJob{
			ID: id, Username: player.Username, Library: player.Library, ScheduleID: "morning", State: "partial",
			Starts: starts, Bytes: size, ManifestRevision: id + "-revision", Nightly: true,
			Stations: []stationProgress{{Segments: []recordingSegment{{AssetID: asset}}}},
		}
		if err := a.put("job", job.ID, owner, job); err != nil {
			t.Fatal(err)
		}
		manifest := recordingManifest{Session: job.ID, Revision: job.ManifestRevision, Name: "Late night", Starts: starts, Duration: 3000,
			Tracks: []recordingTrack{{StationID: "partial", Name: "Prog", Segments: []recordingSegment{
				{AssetID: asset, Hash: sum, Bytes: size, Start: 0, Duration: 1000},
				{AssetID: asset, Hash: sum, Bytes: size, Start: 2000, Duration: 1000, MediaStart: 1000},
			}}, {StationID: "failed", Name: "Failed station"}}}
		result, err := a.buildNightlyPack(context.Background(), key, job, manifest)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Stations) != 1 || len(result.Stations[0].Playable) != 2 ||
			result.Stations[0].Playable[1] != [2]int64{2000, 3000} {
			t.Fatal("invalid prepared coverage", result.Stations)
		}
		index := result.SeekIndexes[sum]
		if index.Role != "seek-index" || !validRevision(index.SHA256) || index.Bytes <= 24 {
			t.Fatal("WROVER AAC index missing", index)
		}
		if err := a.commitNightlyPack(key, job, result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	build := func(id string, starts time.Time) preparedNightly {
		return buildFor(alice, id, starts)
	}
	first := build("first", start)
	path := "/api/pod-dock/radio-edition?prepared=1"
	failedInput := recordingManifest{Session: "broken", Revision: "bad", Starts: start.Add(time.Hour), Duration: 1000,
		Tracks: []recordingTrack{{StationID: "broken", Name: "Broken source", Segments: []recordingSegment{
			{AssetID: "sample", Hash: digest("bad"), Bytes: size, Duration: 1000},
		}}}}
	if _, err := a.buildNightlyPack(context.Background(), key, recordingJob{Username: alice.Username, Library: library, ScheduleID: "morning"}, failedInput); err == nil {
		t.Fatal("prepared a source that failed its checksum")
	}
	code, body := request("GET", path, aliceKey, "")
	if code != 200 || !bytes.Contains(body, []byte(first.Revision)) {
		t.Fatal(code, string(body))
	}
	code, body = request("GET", path, bobKey, "")
	if code != 200 || !bytes.Contains(body, []byte(`"data":null`)) {
		t.Fatal("another account can inspect the edition", code, string(body))
	}
	clip := "/api/pod-dock/radio-clip?revision=" + first.Revision + "&file=" + first.Stations[0].File
	code, _ = request("GET", clip, bobKey, "")
	if code != 404 {
		t.Fatal("another account can read the clip", code)
	}
	failed := recordingJob{ID: "failed", Username: alice.Username, Library: library,
		ScheduleID: "morning", Starts: start.Add(time.Hour), State: "failed", Nightly: true}
	if err = a.put("job", failed.ID, owner, failed); err != nil {
		t.Fatal(err)
	}
	// This pack is never fetched. Its encoded clip and source must still be reclaimed.
	unused := build("unused", start.Add(12*time.Hour))
	second := build("second", start.Add(24*time.Hour))
	plan := "/api/pod-dock/sync-manifest?profile=packed-x-v1"
	code, body = request("GET", plan, aliceKey, "")
	alicePlan := decodeData[podSyncManifest](t, body)
	if code != 200 || alicePlan.Player != alice.ID || alicePlan.Radio.Revision != second.Revision ||
		len(alicePlan.Radio.Assets) != 1 || alicePlan.Radio.Assets[0].SHA256 != second.Stations[0].SHA256 {
		t.Fatal("wrong prepared plan", code, alicePlan)
	}
	code, body = request("GET", plan, bobKey, "")
	bobPlan := decodeData[podSyncManifest](t, body)
	if code != 200 || bobPlan.Player == alice.ID || len(bobPlan.Radio.Assets) != 0 {
		t.Fatal("another account can inspect prepared assets", code, bobPlan)
	}
	if err := a.put(nightlySelectionKind, nightlyKey(bob.Username, bob.Library), accountID(bob.Username), "morning"); err != nil {
		t.Fatal(err)
	}
	bobEdition := buildFor(bob, "bob-current", start)
	retiredPaths := []string{
		filepath.Join(a.nightlyPackRoot(), first.Revision),
		filepath.Join(a.nightlyPackRoot(), unused.Revision),
		filepath.Join(filepath.Dir(source), "sample-first.m4a"),
		filepath.Join(filepath.Dir(source), "sample-unused.m4a"),
	}
	var allocated int64
	for _, retired := range retiredPaths {
		err := filepath.Walk(retired, func(_ string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				allocated += info.Sys().(*syscall.Stat_t).Blocks * 512
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := a.list("job", "*")
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.retireNightlyPacks(a.now(), jobs)
	a.mu.Unlock()
	if err := a.get("job", failed.ID, owner, &failed); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("superseded failed nightly remained in storage", err)
	}
	// The old artifact was already superseded when the process restarted.
	orphan := filepath.Join(a.nightlyPackRoot(), digest("unpublished artifact"))
	if err := os.Mkdir(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	h.restart()
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("uncommitted artifact survived restart", err)
	}
	a = h.app.Config.Handler.(*Server).v1
	code, body = request("GET", clip, aliceKey, "bytes=0-511")
	if code != 206 || len(body) != 512 {
		t.Fatal("old edition was reclaimed before the active transfer released", code, len(body))
	}
	sourcePath := "/api/pod-dock/radio-source?revision=" + first.Revision + "&file=sample-first"
	idx := first.SeekIndexes[sum]
	indexPath := "/api/pod-dock/radio-source?revision=" + first.Revision + "&file=" + idx.ID
	if code, body := request("GET", indexPath, aliceKey, ""); code != 200 || !bytes.HasPrefix(body, []byte("WFS1")) || digest(string(body)) != idx.SHA256 {
		t.Fatal("prepared seek table did not survive restart", code)
	}
	if code, body := request("GET", sourcePath, aliceKey, "bytes=0-511"); code != 206 || len(body) != 512 {
		t.Fatal("leased source did not survive restart", code, len(body))
	}
	if code, _ := request("GET", sourcePath, bobKey, ""); code != 404 {
		t.Fatal("different owner could download source", code)
	}
	code, _ = request("POST", clip, aliceKey, "")
	if code != 204 {
		t.Fatal("clip release failed", code)
	}
	a.mu.Lock()
	a.retireNightlyPacks(a.now(), nil)
	a.cleanupRecordingGarbage(128)
	a.mu.Unlock()
	for _, retired := range retiredPaths {
		if _, err := os.Stat(retired); !os.IsNotExist(err) {
			t.Fatal("superseded source or unused pack still present", err)
		}
	}
	if _, err := os.Stat(filepath.Join(a.nightlyPackRoot(), second.Revision)); err != nil {
		t.Fatal("current pack lost", err)
	}
	if code, body := request("GET", path, bobKey, ""); code != 200 || !bytes.Contains(body, []byte(bobEdition.Revision)) {
		t.Fatal("Alice's rollover hid Bob's current edition", code)
	}
	bobClip := "/api/pod-dock/radio-clip?revision=" + bobEdition.Revision + "&file=" + bobEdition.Stations[0].File
	if code, body := request("GET", bobClip, bobKey, ""); code != 200 || digest(string(body)) != bobEdition.Stations[0].SHA256 {
		t.Fatal("Alice's rollover broke Bob's current prepared edition", code)
	}
	bobSource := "/api/pod-dock/radio-source?revision=" + bobEdition.Revision + "&file=sample-bob-current"
	if code, body := request("GET", bobSource, bobKey, ""); code != 200 || digest(string(body)) != sum {
		t.Fatal("Alice's rollover broke Bob's current source", code)
	}
	if code, _ := request("GET", bobClip, aliceKey, ""); code != 404 {
		t.Fatal("Alice can fetch Bob's current prepared edition", code)
	}
	t.Logf("Reclaimed %d allocated bytes across two retired source and prepared pairs", allocated)
	if code, _ := request("GET", path, aliceKey, ""); code != 200 {
		t.Fatal("could not lease second edition", code)
	}
	final := build("third", start.Add(36*time.Hour))
	a.mu.Lock()
	a.retireNightlyPacks(a.now().Add(4*time.Hour), nil)
	a.cleanupRecordingGarbage(128)
	a.mu.Unlock()
	if _, err := os.Stat(filepath.Join(a.nightlyPackRoot(), second.Revision)); !os.IsNotExist(err) {
		t.Fatal("abandoned lease kept superseded edition", err)
	}
	if _, err := os.Stat(filepath.Join(a.nightlyPackRoot(), final.Revision)); err != nil {
		t.Fatal("lease cleanup removed the current edition", err)
	}
}
