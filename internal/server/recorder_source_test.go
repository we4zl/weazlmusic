package server

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestRecorderOriginalProfileIsPerOwner(t *testing.T) {
	cfg := Config{CaptureSourceUser: "alice"}
	if !cfg.recordsOriginalAudio("alice") || cfg.recordsOriginalAudio("bob") ||
		sourceAudioFormat("audio/aac") != "aac" || sourceAudioFormat("audio/mpeg") != "mp3" ||
		sourceAudioFormat("audio/ogg") != "" {
		t.Fatal("original capture was selected for the wrong owner or source")
	}
}

func TestSourceCopyRecorderPackets(t *testing.T) {
	if !mediaToolsAvailable() {
		t.Skip("recording media tools unavailable")
	}
	for _, codec := range []struct {
		name, encoder, container, suffix, sourceLength string
		segmentSeconds, segmentCount, jobSeconds       int
	}{
		{"aac", "aac", "adts", ".m4a", "6.25", 2, 4, 8},
		{"mp3", "libmp3lame", "mp3", ".mp3", "60.25", 5, 13, 63},
	} {
		t.Run(codec.name, func(t *testing.T) {
			dir := t.TempDir()
			source, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i",
				"sine=duration="+codec.sourceLength+":sample_rate=44100", "-c:a", codec.encoder, "-b:a", "128k",
				"-f", codec.container, "pipe:1").Output()
			if err != nil {
				t.Fatal(err)
			}
			raw := filepath.Join(dir, "source."+codec.container)
			if err := os.WriteFile(raw, source, 0600); err != nil {
				t.Fatal(err)
			}
			pipeline, err := startRecorderSourceCopy(dir, codec.segmentSeconds, codec.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := bytes.NewReader(source).WriteTo(pipeline.Input); err != nil {
				t.Fatal(err)
			}
			pipeline.Input.Close()
			if err := pipeline.wait(); err != nil {
				t.Fatal(err)
			}
			files, err := filepath.Glob(filepath.Join(dir, "0*"+codec.suffix))
			if err != nil || len(files) != codec.segmentCount {
				t.Fatalf("segments %v: %v", files, err)
			}
			var packets []string
			for _, path := range files {
				if _, err = probeRecordingAudio(path, true); err != nil {
					t.Fatal(err)
				}
				packets = append(packets, packetHashes(t, path)...)
			}
			want := packetHashes(t, raw)
			if codec.name == "aac" {
				// ADTS carries framing headers that the MP4 muxer removes. Use
				// one reference stream-copy to compare compressed payloads.
				rewrapped := filepath.Join(dir, "reference.m4a")
				if out, err := exec.Command("ffmpeg", "-v", "error", "-i", raw,
					"-c:a", "copy", "-bsf:a", "aac_adtstoasc", rewrapped).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
				want = packetHashes(t, rewrapped)
			}
			if !slices.Equal(want, packets) {
				t.Fatalf("payload order changed: %d source packets, %d output packets", len(want), len(packets))
			}
			// Recover completed staging files with original capture disabled.
			// The persisted attempt mode is needed for the mono AAC fixture.
			h := setup(t)
			a := h.app.Config.Handler.(*Server).v1
			a.cancel()
			a.wg.Wait()
			start := time.Now().UTC()
			job := a.makeJob("original-job", "", scheduleInput{Starts: start, Ends: start.Add(time.Duration(codec.jobSeconds) * time.Second)},
				&session{User: "alice"}, []nativeStation{{ID: "station", Name: "Original"}})
			if err := a.put("job", job.ID, accountID(job.Username), job); err != nil {
				t.Fatal(err)
			}
			for name, payload := range map[string]string{"source-format": codec.name, "anchor.json": "0"} {
				if err := writeDurable(filepath.Join(dir, name), []byte(payload)); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.recoverAttempt(job, 0, dir); err != nil {
				t.Fatal(err)
			}
			if err := a.get("job", job.ID, accountID(job.Username), &job); err != nil {
				t.Fatal(err)
			}
			segments := job.Stations[0].Segments
			if len(segments) != len(files) {
				t.Fatalf("recovered %d original segments, want %d", len(segments), len(files))
			}
			if replacements := a.compactRecording(context.Background(), &job); len(replacements) != 0 {
				t.Fatalf("compaction replaced %d original segments", len(replacements))
			}
			var recovered []string
			var end int64
			for _, segment := range job.Stations[0].Segments {
				if !segment.Original {
					t.Fatal("the recovered original lost its capture mode")
				}
				if segment.Start != end {
					t.Fatalf("continuous source gained a gap or overlap at %d ms, want %d ms", segment.Start, end)
				}
				end += segment.Duration
				recovered = append(recovered, packetHashes(t, filepath.Join(a.s.cfg.DataDir, "recordings", segment.filename()))...)
			}
			if !slices.Equal(want, recovered) {
				t.Fatalf("published packet order changed: %d source packets, %d published packets", len(want), len(recovered))
			}
			t.Logf("%d original packet hashes matched across %d segments", len(packets), len(files))
		})
	}
}
