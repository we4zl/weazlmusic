package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

var practiceVideoID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

func (s *Server) practiceYouTube(w http.ResponseWriter, r *http.Request, se *session) {
	id := r.PathValue("id")
	if !practiceVideoID.MatchString(id) {
		fail(w, 400, "Invalid YouTube video ID")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	stop := context.AfterFunc(se.ctx, cancel)
	defer stop()
	video := "https://www.youtube.com/watch?v=" + id
	if r.Method == "POST" {
		s.practiceAudio(w, ctx, video)
		return
	}
	cover := r.PathValue("kind") == "cover"
	address := "https://www.youtube.com/oembed?format=json&url=" + url.QueryEscape(video)
	if cover {
		address = "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
	} else if r.PathValue("kind") != "info" {
		http.NotFound(w, r)
		return
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		fail(w, 502, "Could not open this video")
		return
	}
	res, err := s.upstream.Do(req)
	if err != nil {
		fail(w, 502, "YouTube is unavailable")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fail(w, 404, "This YouTube video is unavailable")
		return
	}
	if cover {
		body, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
		if err != nil || len(body) > 1<<20 || http.DetectContentType(body) != "image/jpeg" {
			fail(w, 502, "Thumbnail unavailable")
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(body)
		return
	}
	var info struct {
		Title  string `json:"title"`
		Author string `json:"author_name"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&info) != nil || info.Title == "" {
		fail(w, 502, "YouTube did not return a title")
		return
	}
	jsonOut(w, 200, map[string]any{"song": map[string]string{"id": id, "title": info.Title, "artist": info.Author}})
}

func (s *Server) practiceAudio(w http.ResponseWriter, parent context.Context, video string) {
	select {
	case s.practiceSlots <- struct{}{}:
		defer func() { <-s.practiceSlots }()
	default:
		fail(w, http.StatusTooManyRequests, "Both practice imports are busy. Try again shortly.")
		return
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// Input is a canonical watch URL constructed from a validated ID. Direct HTTPS
	// audio formats avoid playlists, live streams, shell commands and postprocessing.
	cmd := exec.CommandContext(ctx, "yt-dlp", "--ignore-config", "--no-plugin-dirs", "--no-cache-dir",
		"--no-playlist", "--quiet", "--no-warnings", "--no-progress", "--socket-timeout", "12", "--retries", "1",
		"--match-filters", "!is_live & duration <= 1200", "--max-filesize", "96M",
		"-f", "bestaudio[protocol=https][ext=m4a]/bestaudio[protocol=https][ext=webm]", "-o", "-", "--", video)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		fail(w, 503, "The YouTube practice importer is unavailable on this server.")
		return
	}
	const limit = 96 << 20
	body, err := io.ReadAll(io.LimitReader(out, limit+1))
	if err != nil || len(body) > limit {
		cancel()
	}
	waitErr := cmd.Wait()
	if len(body) > limit {
		fail(w, 413, "This video exceeds the 96 MiB practice limit.")
		return
	}
	if err != nil || waitErr != nil || len(body) == 0 {
		fail(w, 422, "Could not open this video’s public audio. Choose a playable video up to 20 minutes long.")
		return
	}
	switch {
	case len(body) > 12 && string(body[4:8]) == "ftyp":
		w.Header().Set("Content-Type", "audio/mp4")
	case bytes.HasPrefix(body, []byte{0x1a, 0x45, 0xdf, 0xa3}):
		w.Header().Set("Content-Type", "audio/webm")
	default:
		fail(w, 502, "YouTube returned an unsupported audio format.")
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}
