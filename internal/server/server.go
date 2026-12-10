package server

import (
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct {
	TranscodeBudgetBytes int64
	TranscodeWorkers     int
	DataDir              string
	SecureCookie         bool
	Now                  func() time.Time
	DisableWorkers       bool
	CaptureBudgetBytes   int64
	CaptureStreams       int
	CaptureSourceAudio   bool
	CaptureSourceUser    string
	AccountBudgetBytes   int64
	ReserveBytes         int64
	RetentionDays        int
	NightlySourceJob     string
	SegmentSeconds       int
	RadioClient          *http.Client
	RadioPrivateOrigins  string
}
type Server struct {
	downloadSlots chan struct{}
	practiceSlots chan struct{}
	v1            *apiV1
	nativeRadio   map[string]*radioHub
	handler       http.Handler
	closeOnce     sync.Once
	moodJobs      map[string]string
	cfg           Config
	upstream      *http.Client
	llm           *http.Client
	radio         *http.Client
	mu            sync.Mutex
	sessions      map[string]*session
	attempts      map[string]attempt
	accountsMu    sync.Mutex
	store         *store
}

func New(cfg Config, assets fs.FS) (http.Handler, error) {
	origins, err := parseRadioOrigins(cfg.RadioPrivateOrigins)
	if err != nil {
		return nil, err
	}
	st, err := newStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	bootstrap := &Server{store: st}
	if err = bootstrap.ensureDefaultAdmin(); err != nil {
		return nil, err
	}
	transport := navidromeTransport()
	llmTransport := navidromeTransport()
	llmTransport.ResponseHeaderTimeout = 120 * time.Second
	s := &Server{llm: &http.Client{Transport: llmTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, moodJobs: map[string]string{}, cfg: cfg, store: st, sessions: map[string]*session{}, attempts: map[string]attempt{}, upstream: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, radio: radioClient(origins...)}
	if cfg.RadioClient != nil {
		s.radio = cfg.RadioClient
	}
	s.v1, err = newV1(s)
	if err != nil {
		return nil, err
	}
	s.downloadSlots = make(chan struct{}, 2)
	s.practiceSlots = make(chan struct{}, 2)
	mux := http.NewServeMux()
	s.v1.routes(mux)
	dock := http.StripPrefix("/api/pod-dock", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if r.TLS == nil && !net.ParseIP(host).IsLoopback() {
			verror(w, 403, "secure_transport_required", "Connect the dock over HTTPS or its private SSH transport.")
			return
		}
		if r.Header.Get("X-Weazl-Pod-Key") == "" {
			verror(w, 403, "unpaired", "Pair this player first.")
			return
		}
		s.v1.dockRequest(w, r)
	}))
	for _, method := range []string{"GET", "PUT", "POST"} {
		mux.Handle(method+" /api/pod-dock/", dock)
	}
	mux.HandleFunc("GET /api/v1/media/assets/{id}", s.v1.asset)
	mux.HandleFunc("HEAD /api/v1/media/assets/{id}", s.v1.asset)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/register", s.register)
	mux.HandleFunc("PUT /api/password", s.auth(s.changePassword))
	mux.HandleFunc("GET /api/admin/config", s.admin(s.adminConfig))
	mux.HandleFunc("PUT /api/admin/config", s.admin(s.saveAdminConfig))
	mux.HandleFunc("PUT /api/connection", s.auth(s.configureConnection))
	mux.HandleFunc("GET /api/llm", s.auth(s.llmSettings))
	mux.HandleFunc("PUT /api/llm", s.auth(s.saveLLM))
	mux.HandleFunc("POST /api/llm/models", s.auth(s.discoverLLM))
	mux.HandleFunc("POST /api/mood", s.connected(s.buildMood))
	mux.HandleFunc("POST /api/logout", s.auth(s.logout))
	mux.HandleFunc("GET /api/me", s.auth(func(w http.ResponseWriter, r *http.Request, se *session) { jsonOut(w, 200, identity(se)) }))
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" /api/practice/pins", s.connected(s.practicePins))
	}
	mux.HandleFunc("GET /api/practice/youtube/{id}/{kind}", s.connected(s.practiceYouTube))
	mux.HandleFunc("POST /api/practice/youtube/{id}/audio", s.connected(s.practiceYouTube))
	mux.HandleFunc("GET /api/library/{method}", s.connected(s.library))
	mux.HandleFunc("POST /api/favorite", s.connected(s.favorite))
	mux.HandleFunc("POST /api/playlists", s.connected(s.playlistWrite))
	mux.HandleFunc("POST /api/playlist-delete", s.connected(s.playlistDelete))
	mux.HandleFunc("GET /api/media/{kind}", s.connected(s.media))
	mux.HandleFunc("GET /api/download/{kind}", s.connected(s.downloadCollection))
	mux.HandleFunc("GET /api/state", s.auth(s.getState))
	mux.HandleFunc("PUT /api/state", s.auth(s.putState))
	mux.HandleFunc("GET /api/radio/directory", s.auth(s.directory))
	mux.HandleFunc("GET /api/radio/stream", s.auth(s.radioStream))
	mux.HandleFunc("GET /api/radio/events", s.auth(s.radioEvents))
	mux.Handle("GET /", http.FileServer(http.FS(assets)))
	s.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		script, ancestors, framing := "'self'", "'none'", "DENY"
		if r.URL.Path == "/practice/desk.html" {
			script, ancestors, framing = "'self' 'wasm-unsafe-eval'", "'self'", "SAMEORIGIN"
		} else if r.URL.Path == "/practice/picker.html" {
			ancestors, framing = "'self'", "SAMEORIGIN"
		} else if r.URL.Path == "/practice/vendor/SignalsmithStretch.js" {
			script = "'self' 'wasm-unsafe-eval'"
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; media-src 'self' blob:; script-src "+script+"; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors "+ancestors+"; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Frame-Options", framing)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			native := strings.HasPrefix(r.URL.Path, "/api/v1/") && (strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || r.URL.Path == "/api/v1/auth/login" || r.URL.Path == "/api/v1/auth/refresh")
			if (!native && r.Header.Get("X-Weazl-Request") != "1") || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				s.requestRejected(w, r, "Request rejected")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, e := url.Parse(origin)
				if e != nil || u.Host != r.Host {
					s.requestRejected(w, r, "Request origin rejected")
					return
				}
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		mux.ServeHTTP(w, r)
	})
	return s, nil
}
func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	jsonOut(w, code, map[string]string{"error": msg})
}
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(v)
}
func Env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }
func (s *Server) Close()                                           { s.closeOnce.Do(func() { s.v1.close() }) }
func itoa(v int64) string                                          { return strconv.FormatInt(v, 10) }

func (s *Server) requestRejected(w http.ResponseWriter, r *http.Request, message string) {
	if strings.HasPrefix(r.URL.Path, "/api/v1/") {
		verror(w, 403, "forbidden", message)
		return
	}
	fail(w, 403, message)
}
