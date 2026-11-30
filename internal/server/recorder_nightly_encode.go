package server

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"unicode/utf8"
)

const (
	nightlyFormat = "ima48-stereo-512-v1"
	nightlyBlock  = 512
	nightlyFrames = 505
	pcmBytesPerMS = 192
)

type nightlyClip struct {
	Identity []any      `json:"identity"`
	Station  string     `json:"stationId"`
	File     string     `json:"file"`
	SHA256   string     `json:"digest"`
	Frames   int64      `json:"frames"`
	Bytes    int64      `json:"size"`
	Playable [][2]int64 `json:"playable"`
}

func nightlyClipSize(ms int64) int64 {
	return (ms*48 + nightlyFrames - 1) / nightlyFrames * nightlyBlock
}

func encodeNightlyTrack(ctx context.Context, dir, root string, duration int64, track recordingTrack) (nightlyClip, error) {
	name := track.Name
	for len(name) > 47 || !utf8.ValidString(name) {
		name = name[:len(name)-1]
	}
	parts := append([]recordingSegment(nil), track.Segments...)
	sort.Slice(parts, func(i, j int) bool { return parts[i].Start < parts[j].Start })
	segments := make([][]any, 0, len(parts))
	clip := nightlyClip{Station: track.StationID, Frames: duration * 48, Bytes: nightlyClipSize(duration), Playable: [][2]int64{}}
	pcm, err := os.CreateTemp(dir, ".pcm-")
	if err != nil {
		return clip, err
	}
	defer os.Remove(pcm.Name())
	defer pcm.Close()
	var end int64
	for _, part := range parts {
		if part.Start < end || part.Duration <= 0 || part.Start+part.Duration > duration || part.MediaStart < 0 ||
			filepath.Base(part.AssetID) != part.AssetID || part.AssetID == "" {
			return clip, errors.New("invalid recording interval")
		}
		if err = decodeNightlyPart(ctx, pcm, filepath.Join(root, part.filename()), part); err != nil {
			return clip, err
		}
		end = part.Start + part.Duration
		segments = append(segments, []any{part.Start, part.Duration, part.MediaStart, part.Hash})
		if n := len(clip.Playable); n > 0 && clip.Playable[n-1][1] == part.Start {
			clip.Playable[n-1][1] = end
		} else {
			clip.Playable = append(clip.Playable, [2]int64{part.Start, end})
		}
	}
	if err = pcm.Truncate(duration * pcmBytesPerMS); err != nil {
		return clip, err
	}
	clip.Identity = []any{"station", nightlyFormat, name, duration, segments}
	identity, err := json.Marshal(clip.Identity)
	if err != nil {
		return clip, err
	}
	clip.File = digest(string(identity)+"/"+track.StationID) + ".WXA"
	wav := filepath.Join(dir, ".station.wav")
	defer os.Remove(wav)
	cmd := mediaCommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-y", "-threads", "1",
		"-f", "s16le", "-ar", "48000", "-ac", "2", "-i", pcm.Name(), "-c:a", "adpcm_ima_wav",
		"-block_size", "512", wav)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return clip, fmt.Errorf("encode IMA station: %w (%s)", runErr, out)
	}
	clip.SHA256, err = publishNightlyClip(wav, filepath.Join(dir, clip.File), clip.Bytes)
	return clip, err
}

func decodeNightlyPart(ctx context.Context, pcm *os.File, path string, part recordingSegment) error {
	if size, sum, err := podHash(path); err != nil || size != part.Bytes || sum != part.Hash {
		return errors.New("recording source failed checksum verification")
	}
	if _, err := pcm.Seek(part.Start*pcmBytesPerMS, io.SeekStart); err != nil {
		return err
	}
	seconds := func(ms int64) string { return fmt.Sprintf("%d.%03d", ms/1000, ms%1000) }
	cmd := mediaCommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file,pipe",
		"-threads", "1", "-ss", seconds(part.MediaStart), "-i", path, "-t", seconds(part.Duration),
		"-map", "0:a:0", "-ar", "48000", "-ac", "2", "-f", "s16le", "pipe:1")
	cmd.Stdout = pcm
	if err := cmd.Run(); err != nil {
		return err
	}
	return pcm.Truncate((part.Start + part.Duration) * pcmBytesPerMS)
}

func publishNightlyClip(wav, dest string, expected int64) (string, error) {
	source, err := os.Open(wav)
	if err != nil {
		return "", err
	}
	defer source.Close()
	var header [12]byte
	if _, err = io.ReadFull(source, header[:]); err != nil || string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return "", errors.New("invalid IMA wave header")
	}
	var chunk [8]byte
	format, hasFrames := false, false
	for {
		if _, err = io.ReadFull(source, chunk[:]); err != nil {
			return "", err
		}
		length := int64(binary.LittleEndian.Uint32(chunk[4:]))
		switch string(chunk[:4]) {
		case "fmt ":
			var fmtBytes [20]byte
			if length != 20 {
				return "", errors.New("invalid IMA format size")
			}
			if _, err = io.ReadFull(source, fmtBytes[:]); err != nil {
				return "", err
			}
			f := binary.LittleEndian
			format = f.Uint16(fmtBytes[:]) == 0x11 && f.Uint16(fmtBytes[2:]) == 2 &&
				f.Uint32(fmtBytes[4:]) == 48000 && f.Uint16(fmtBytes[12:]) == nightlyBlock &&
				f.Uint16(fmtBytes[14:]) == 4 && f.Uint16(fmtBytes[18:]) == nightlyFrames
			continue
		case "fact":
			hasFrames = length >= 4
		case "data":
			if !format || !hasFrames || length != expected || expected <= 0 {
				return "", errors.New("IMA output has the wrong geometry")
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return "", err
			}
			hash := sha256.New()
			_, err = io.CopyN(io.MultiWriter(out, hash), source, length)
			err = errors.Join(err, out.Sync(), out.Close())
			if err != nil {
				return "", err
			}
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
		if _, err = source.Seek(length+length%2, io.SeekCurrent); err != nil {
			return "", err
		}
	}
}
