package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestNativeNightlyPublicationAndRetirement(t *testing.T) {
	h := setup(t)
	h.login("alice")
	c := h.native("alice", "native nightly")
	_, raw, _ := h.vrequest("POST", "portable/devices", map[string]string{"name": "native Mini"}, c.Access, nil)
	pair := decodeData[struct {
		Device namedPod `json:"device"`
		Key    string   `json:"pairingKey"`
	}](t, raw)
	player := pair.Device
	owner, key := accountID(player.Username), nightlyKey(player.Username, player.Library)
	a := h.app.Config.Handler.(*Server).v1
	if err := a.put(nightlySelectionKind, key, owner, "coffee"); err != nil {
		t.Fatal(err)
	}
	var allocated int64
	create := func(id string, start time.Time, missing bool) (recordingJob, recordingManifest, string) {
		t.Helper()
		body := []byte("immutable test asset " + id)
		asset := digest(id)[:40]
		segment := recordingSegment{AssetID: asset, Bytes: int64(len(body)), Hash: digest(string(body)),
			Start: nativeWindowMS - 1000, Duration: 2000, Codec: "aac-lc", ContentType: "audio/mp4"}
		file := filepath.Join(a.s.cfg.DataDir, "recordings", segment.filename())
		if !missing {
			if err := os.WriteFile(file, body, 0600); err != nil {
				t.Fatal(err)
			}
			stat, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			allocated += stat.Sys().(*syscall.Stat_t).Blocks * 512
		}
		j := recordingJob{ID: id, Username: player.Username, Library: player.Library, ScheduleID: "coffee",
			State: "partial", Starts: start, Nightly: true, ManifestRevision: digest(id + "/manifest"), Bytes: segment.Bytes,
			Stations: []stationProgress{{Segments: []recordingSegment{segment}}}}
		m := recordingManifest{Session: id, Revision: j.ManifestRevision, Starts: start, Duration: 2 * nativeWindowMS,
			Bytes: segment.Bytes, Tracks: []recordingTrack{{Name: "One", Segments: []recordingSegment{segment}}}}
		if err := a.put("job", id, owner, j); err != nil {
			t.Fatal(err)
		}
		return j, m, file
	}
	call := func(method, path, byteRange string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, h.app.URL+"/api/pod-dock"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Weazl-Pod-Key", pair.Key)
		req.Header.Set("X-Weazl-Request", "1")
		req.Header.Set("Range", byteRange)
		res, err := h.app.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	readBody := func(res *http.Response) []byte {
		t.Helper()
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	start := a.now().Add(-48 * time.Hour)
	first, original, old := create("first", start, false)
	unused, never, unusedPath := create("unused", start.Add(12*time.Hour), false)
	reclaimed := allocated
	last, replacement, _ := create("last", start.Add(24*time.Hour), false)
	broken, incomplete, _ := create("broken", start.Add(36*time.Hour), true)
	windows := nativeWindows(original)
	asset := original.Tracks[0].Segments[0].AssetID
	if len(windows) != 2 || !slices.Equal(windows[0].Assets, []string{asset}) ||
		!slices.Equal(windows[1].Assets, []string{asset}) {
		t.Fatal("a boundary asset must be available for both windows", windows)
	}
	a.mu.Lock()
	err := a.publishNativeNightly(key, first, original)
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// Pin the native edition before any WXA build exists.
	edition := call("GET", "/radio-edition?native=1", "")
	offer := decodeData[struct {
		Revision string `json:"revision"`
		Windows  []nativeWindow
	}](t, readBody(edition))
	if edition.StatusCode != 200 || len(offer.Windows) != 2 || !validRevision(offer.Revision) {
		t.Fatal("native editions must publish independently", edition.StatusCode, offer)
	}
	a.mu.Lock()
	unusedErr := a.publishNativeNightly(key, unused, never)
	lastErr := a.publishNativeNightly(key, last, replacement)
	brokenErr := a.publishNativeNightly(key, broken, incomplete)
	a.mu.Unlock()
	if unusedErr != nil || lastErr != nil || brokenErr == nil {
		t.Fatal(unusedErr, lastErr, brokenErr)
	}
	h.restart()
	a = h.app.Config.Handler.(*Server).v1
	reclaimedPaths := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		jobs, err := a.list("job", "*")
		if err != nil {
			t.Fatal(err)
		}
		a.retireNightlyPacks(a.now(), jobs)
		a.cleanupRecordingGarbage(32)
	}
	reclaimedPaths()
	if _, err := os.Stat(unusedPath); !os.IsNotExist(err) {
		t.Fatal("never-downloaded native edition was retained", err)
	}
	served := call("GET", "/radio-source?revision="+offer.Revision+"&file="+asset, "bytes=0-3")
	if served.StatusCode != 206 || len(readBody(served)) != 4 {
		t.Fatal("old lease was not available after restart", served.StatusCode)
	}
	release := call("POST", "/radio-clip?revision="+offer.Revision, "")
	release.Body.Close()
	if release.StatusCode != 204 {
		t.Fatal(release.StatusCode)
	}
	reclaimedPaths()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("native edition remained after the last lease", err)
	}
	t.Logf("reclaimed %d allocated bytes across the leased and never-downloaded editions", reclaimed)
}
