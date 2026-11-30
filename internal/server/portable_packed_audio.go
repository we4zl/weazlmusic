package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

const packedMusicProfile = "packed-x-original-v1"
const nativeMiniMusicProfile = "mini-native-original-v1"

// Match the mounted-card helper: pass through its accepted formats, and
// convert only unsupported inputs to the same 160 kbps stereo AAC profile.
func preparePackedAudio(ctx context.Context, source string, native bool) (path, suffix string, err error) {
	probe, err := mediaCommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-select_streams", "a:0",
		"-show_entries", "stream=codec_name,profile,channels,sample_rate:format=format_name", "-of", "json", source).Output()
	var media struct {
		Streams []struct {
			Codec    string `json:"codec_name"`
			Profile  string
			Channels int
			Rate     string `json:"sample_rate"`
		}
		Format struct {
			Name string `json:"format_name"`
		}
	}
	if err != nil || json.Unmarshal(probe, &media) != nil || len(media.Streams) != 1 {
		return "", "", errors.New("unsupported packed audio input")
	}
	stream := media.Streams[0]
	formats := strings.Split(media.Format.Name, ",")
	isMP4 := strings.Contains(","+media.Format.Name+",", ",mp4,")
	if native {
		if (stream.Rate == "44100" || stream.Rate == "48000") && (stream.Channels == 1 || stream.Channels == 2) {
			if stream.Codec == "mp3" && formats[0] == "mp3" {
				return source, ".mp3", nil
			}
			if isMP4 && stream.Codec == "aac" && stream.Profile == "LC" {
				return source, ".m4a", nil
			}
		}
		return "", "", errors.New("unsupported Mini original")
	}
	if stream.Channels == 1 || stream.Channels == 2 {
		switch [2]string{stream.Codec, formats[0]} {
		case [2]string{"flac", "flac"}:
			return source, ".flac", nil
		case [2]string{"mp3", "mp3"}:
			return source, ".mp3", nil
		case [2]string{"pcm_s16le", "wav"}:
			return source, ".wav", nil
		}
		if isMP4 &&
			(stream.Codec == "alac" || stream.Codec == "aac" && stream.Profile == "LC") {
			return source, ".m4a", nil
		}
	}
	target := source + ".m4a"
	encode := mediaCommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file,pipe", "-threads", "1", "-i", source,
		"-map", "0:a:0", "-map_metadata", "0", "-ac", "2", "-ar", "44100",
		"-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart", "-threads", "1",
		"-fs", itoa(podOutputLimit), target)
	if err := encode.Run(); err != nil {
		return "", "", err
	}
	return target, ".m4a", nil
}

func (a *apiV1) podPublishPacked(ctx context.Context, se *session, source, sourceHash, profile string) (podRepresentation, error) {
	p := a.pod
	encoder := digest(p.encoder + ":" + profile)
	id := "packed-" + digest(a.libraryID(se)+":"+sourceHash+":"+encoder)
	p.mu.Lock()
	cached, ok := a.podPinLocked(id, a.now().Add(time.Hour))
	p.mu.Unlock()
	if ok {
		return cached, nil
	}
	target, suffix, err := preparePackedAudio(ctx, source, profile == nativeMiniMusicProfile)
	if err != nil {
		return podRepresentation{}, err
	}
	length, hash, err := podHash(target)
	if err != nil || length == 0 || length >= podOutputLimit || target != source && length > podOutputLimit-(1<<20) {
		return podRepresentation{}, errors.New("packed audio size limit")
	}
	fd, err := os.Open(target)
	if err != nil {
		return podRepresentation{}, err
	}
	err = fd.Sync()
	fd.Close()
	if err != nil {
		return podRepresentation{}, err
	}
	rep := podRepresentation{ID: id, SourceHash: sourceHash, Encoder: encoder,
		Bytes: length, Hash: hash, Suffix: suffix, Used: a.now(), Pin: a.now().Add(time.Hour)}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err = os.Rename(target, p.path(id)); err == nil {
		err = syncDir(p.root)
	}
	if err == nil {
		err = a.put("pod-representation", id, "", rep)
	}
	if err != nil {
		_ = os.Remove(p.path(id))
		return rep, err
	}
	p.reps[id] = rep
	return rep, nil
}
