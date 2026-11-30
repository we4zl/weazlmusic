package server

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

func BenchmarkTwoMiniNightlies(b *testing.B) {
	duration := int64(60)
	if value := os.Getenv("MINI_BENCH_SECONDS"); value != "" {
		var err error
		duration, err = strconv.ParseInt(value, 10, 64)
		if err != nil || duration <= 0 || duration > 16200 {
			b.Fatal("MINI_BENCH_SECONDS must be 1–16200")
		}
	}
	dir := b.TempDir()
	source := filepath.Join(dir, "recordings", "tone.m4a")
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		b.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-n", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=660:sample_rate=44100",
		"-t", itoa(duration), "-ac", "2", "-c:a", "aac", "-b:a", "128k", source)
	if output, err := cmd.CombinedOutput(); err != nil {
		b.Fatal(err, string(output))
	}
	bytes, hash, err := podHash(source)
	if err != nil {
		b.Fatal(err)
	}
	handler, err := New(Config{DataDir: dir}, fstest.MapFS{"index.html": {Data: []byte("fixture")}})
	if err != nil {
		b.Fatal(err)
	}
	server := handler.(*Server)
	b.Cleanup(server.Close)
	a := server.v1
	var tracks []recordingTrack
	for station := range 6 {
		tracks = append(tracks, recordingTrack{Name: fmt.Sprintf("Station %d", station+1), StationID: itoa(int64(station)),
			Segments: []recordingSegment{{AssetID: "tone", Duration: duration * 1000, Bytes: bytes, Hash: hash}}})
	}
	usage := func() int64 {
		var result int64
		_ = filepath.WalkDir(a.nightlyPackRoot(), func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if info, e := d.Info(); e == nil {
					result += info.Sys().(*syscall.Stat_t).Blocks * 512
				}
			}
			return nil
		})
		return result
	}
	var peak atomic.Int64
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			peak.Store(max(peak.Load(), usage()))
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	var total int64
	b.ResetTimer()
	for i := range b.N {
		var wg sync.WaitGroup
		result := make([]preparedNightly, 2)
		errs := make([]error, 2)
		wg.Add(2)
		for user := range 2 {
			go func() {
				defer wg.Done()
				id := fmt.Sprintf("%d-%d", i, user)
				j := recordingJob{Username: id, Library: "fixture", ScheduleID: "night"}
				m := recordingManifest{Session: id, Revision: "1", Duration: duration * 1000, Tracks: tracks}
				result[user], errs[user] = a.buildNightlyPack(ctx, id, j, m)
			}()
		}
		wg.Wait()
		for user, err := range errs {
			if err != nil {
				b.Fatal(err)
			}
			total += result[user].Bytes
			b.Logf("edition %d: %.2f s, %d bytes", user+1, result[user].EncodeSeconds, result[user].Bytes)
		}
	}
	b.StopTimer()
	stop()
	<-done
	b.ReportMetric(float64(peak.Load()), "peak_prepared_B")
	b.ReportMetric(float64(total)/float64(b.N), "final_prepared_B")
	b.ReportMetric(float64(bytes), "single_source_B")
}
