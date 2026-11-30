package server

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"time"
)

func diskReserveOK(dir string, reserve int64) bool {
	var fs syscall.Statfs_t
	return syscall.Statfs(dir, &fs) == nil && int64(fs.Bavail)*int64(fs.Bsize) > reserve+(1<<20)
}
func writeDurable(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	return closeErr
}
func syncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func probeMedia(path string) (int64, error) {
	return probeRecordingAudio(path, false)
}

var errRecordingAudioFormat = errors.New("unsupported recording audio format")

func probeRecordingAudio(path string, native bool) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, e := mediaCommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "format=duration:stream=codec_name,profile,sample_rate,channels", "-of", "json", path).Output()
	if e != nil {
		return 0, errors.New("media validation failed")
	}
	var p struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Codec    string `json:"codec_name"`
			Profile  string `json:"profile"`
			Rate     string `json:"sample_rate"`
			Channels int    `json:"channels"`
		} `json:"streams"`
	}
	if json.Unmarshal(out, &p) != nil || len(p.Streams) != 1 {
		return 0, errors.New("output has no supported audio")
	}
	stream := p.Streams[0]
	aac := filepath.Ext(path) == ".m4a" && stream.Codec == "aac" && stream.Profile == "LC"
	mp3 := filepath.Ext(path) == ".mp3" && stream.Codec == "mp3"
	if !native && (!aac || stream.Rate != "44100" || stream.Channels != 2) ||
		native && ((!aac && !mp3) || stream.Channels < 1 || stream.Channels > 2 ||
			(stream.Rate != "44100" && stream.Rate != "48000")) {
		return 0, errRecordingAudioFormat
	}
	seconds, e := strconv.ParseFloat(p.Format.Duration, 64)
	if e != nil || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0, errors.New("invalid media duration")
	}
	return int64(math.Round(seconds * 1000)), nil
}
func (a *apiV1) recoverAttempt(initial recordingJob, index int, dir string) error {
	anchor, e := os.ReadFile(filepath.Join(dir, "anchor.json"))
	if e != nil {
		return nil
	}
	var base int64
	if json.Unmarshal(anchor, &base) != nil {
		return nil
	}
	f, e := os.Open(filepath.Join(dir, "segments.csv"))
	if e != nil {
		return nil
	}
	reader := csv.NewReader(f)
	reader.FieldsPerRecord = -1
	rows, _ := reader.ReadAll()
	f.Close()
	sourceFormat, _ := os.ReadFile(filepath.Join(dir, "source-format"))
	for _, row := range rows {
		if len(row) != 3 {
			continue
		}
		start, e := strconv.ParseFloat(row[1], 64)
		if e != nil || !isFinite(start) {
			continue
		}
		name := filepath.Base(row[0])
		ext := filepath.Ext(name)
		if ext != ".m4a" && ext != ".mp3" {
			continue
		}
		id := digest(initial.ID + initial.Stations[index].StationID + filepath.Base(dir) + name)[:40]
		source := filepath.Join(dir, name)
		target := filepath.Join(a.s.cfg.DataDir, "recordings", id+ext)
		a.mu.Lock()
		var existing assetRecord
		e = a.get("asset", id, accountID(initial.Username), &existing)
		a.mu.Unlock()
		if e == nil {
			continue
		}
		// A crash after rename but before the SQLite commit leaves a recoverable immutable file.
		if _, e = os.Stat(source); os.IsNotExist(e) {
			source = target
		}
		original := ext == ".mp3" || (ext == ".m4a" && string(sourceFormat) == "aac")
		duration, e := probeRecordingAudio(source, original || a.s.cfg.CaptureSourceAudio)
		if e != nil {
			if original && errors.Is(e, errRecordingAudioFormat) {
				return e
			}
			continue
		}
		file, e := os.Open(source)
		if e != nil {
			continue
		}
		h := sha256.New()
		size, e := io.Copy(h, file)
		file.Close()
		if e != nil || size <= 0 {
			continue
		}
		hash := hex.EncodeToString(h.Sum(nil))
		startMs := int64(math.Round(start * 1000))
		at := base + startMs
		if at < 0 || at >= initial.Duration {
			continue
		}
		if original {
			// The muxer reports both boundaries on one clock. Rounding a
			// probed MP3 duration independently can overlap the next row
			// by a millisecond and cause that entire segment to be dropped.
			if end, err := strconv.ParseFloat(row[2], 64); err == nil && isFinite(end) {
				span := int64(math.Round(end*1000)) - startMs
				if span > 0 && span >= duration-1 && span <= duration+1 {
					duration = span
				}
			}
		}
		duration = min(duration, initial.Duration-at)
		a.mu.Lock()
		var j recordingJob
		if a.get("job", initial.ID, accountID(initial.Username), &j) != nil || j.Tombstone {
			a.mu.Unlock()
			return nil
		}
		p := &j.Stations[index]
		overlap := false
		for _, seg := range p.Segments {
			if at < seg.Start+seg.Duration && at+duration > seg.Start {
				overlap = true
			}
		}
		if overlap {
			a.mu.Unlock()
			continue
		}
		if !a.recordingSegmentFits(j, p.Bytes, size) {
			p.Error = "Recording storage limit reached."
			_ = a.put("job", j.ID, accountID(j.Username), j)
			a.mu.Unlock()
			return nil
		}
		file, e = os.OpenFile(source, os.O_RDWR, 0600)
		if e == nil {
			e = file.Sync()
			file.Close()
		}
		if e == nil && source != target {
			e = os.Rename(source, target)
		}
		if e == nil {
			e = syncDir(filepath.Dir(target))
		}
		if e != nil {
			a.mu.Unlock()
			continue
		}
		codec, contentType := "aac-lc", "audio/mp4"
		if ext == ".mp3" {
			codec, contentType = "mp3", "audio/mpeg"
		}
		seg := recordingSegment{ID: id, AssetID: id, Start: at, Duration: duration, Bytes: size,
			Hash: hash, ContentType: contentType, Codec: codec, Original: original}
		p.Segments = append(p.Segments, seg)
		sort.Slice(p.Segments, func(i, k int) bool { return p.Segments[i].Start < p.Segments[k].Start })
		p.Bytes += size
		p.Duration += duration
		p.State = "recording"
		p.Error = ""
		j.Bytes += size
		j.Version++
		ar := assetRecord{id, j.ID, id + ext, size, hash, duration}
		ab, ae := a.seal(ar)
		jb, je := a.seal(j)
		if ae == nil && je == nil {
			tx, e := a.db.Begin()
			if e == nil {
				_, e = tx.Exec("INSERT OR IGNORE INTO records VALUES('asset',?,?,?)", id, accountID(j.Username), ab)
				if e == nil {
					_, e = tx.Exec("UPDATE records SET body=? WHERE kind='job' AND id=?", jb, j.ID)
				}
				if e == nil {
					e = tx.Commit()
				} else {
					_ = tx.Rollback()
				}
			}
		}
		a.mu.Unlock()
	}
	return nil
}
func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }
