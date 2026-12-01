// Package server is the Rankfile relay: accounts, presence, invites and game relay.
package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SkillfulHacking/rankfile/relay/internal/store"
	"github.com/SkillfulHacking/rankfile/relay/internal/webauthn"
)

const Version = "0.1.0"

type Config struct {
	Name        string   // shown in /api/health
	PublicURL   string   // how browsers reach this relay, e.g. https://relay.example.net
	AppOrigins  []string // origins allowed to call the API and receive links ("*" = any)
	OpenSignup  bool     // allow name-only accounts (trusted LAN / mesh)
	WebDir      string   // optional: serve the built web app from here
	TrustProxy  bool     // use X-Forwarded-For for rate limits
	SessionTTL  time.Duration
	Mail        MailConfig
	Passkeys    *webauthn.Config // nil = passkeys off
	Logger      *slog.Logger
	MagicLinkTo func(email, link string) // test hook; nil = real delivery
}

type Server struct {
	cfg    Config
	db     *store.Store
	hub    *Hub
	mux    *http.ServeMux
	limits *limiter
	log    *slog.Logger

	pkMu       sync.Mutex
	pkSessions map[string]pkSession // passkey ceremonies in flight
}

type pkSession struct {
	challenge string
	userID    string // registration only
	expires   time.Time
}

func New(cfg Config, db *store.Store) *Server {
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 90 * 24 * time.Hour
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if cfg.Name == "" {
		cfg.Name = "Rankfile relay"
	}
	s := &Server{cfg: cfg, db: db, mux: http.NewServeMux(), limits: newLimiter(), log: cfg.Logger, pkSessions: map[string]pkSession{}}
	s.hub = newHub(s)
	s.routes()
	return s
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/health", s.health)
	m.HandleFunc("POST /api/auth/magic/start", s.magicStart)
	m.HandleFunc("POST /api/auth/magic/verify", s.magicVerify)
	m.HandleFunc("POST /api/auth/guest", s.guest)
	m.HandleFunc("POST /api/auth/logout", s.auth(s.logout))
	m.HandleFunc("POST /api/auth/passkey/register/begin", s.auth(s.passkeyRegisterBegin))
	m.HandleFunc("POST /api/auth/passkey/register/finish", s.auth(s.passkeyRegisterFinish))
	m.HandleFunc("POST /api/auth/passkey/login/begin", s.passkeyLoginBegin)
	m.HandleFunc("POST /api/auth/passkey/login/finish", s.passkeyLoginFinish)
	m.HandleFunc("GET /api/me", s.auth(s.getMe))
	m.HandleFunc("PATCH /api/me", s.auth(s.patchMe))
	m.HandleFunc("POST /api/invites", s.auth(s.createInvite))
	m.HandleFunc("GET /api/invites/{token}", s.getInvite)
	m.HandleFunc("DELETE /api/invites/{token}", s.auth(s.revokeInvite))
	m.HandleFunc("POST /api/invites/{token}/accept", s.auth(s.acceptInvite))
	m.HandleFunc("POST /api/invites/{token}/email", s.auth(s.emailInvite))
	m.HandleFunc("GET /api/games", s.auth(s.listGames))
	m.HandleFunc("GET /api/games/{id}", s.auth(s.getGame))
	m.HandleFunc("GET /api/ws", s.hub.serveWS)
	if s.cfg.WebDir != "" {
		m.Handle("GET /", s.static(s.cfg.WebDir))
	}
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Cache-Control", "no-store")
			h.Set("Referrer-Policy", "no-referrer")
			if origin := r.Header.Get("Origin"); origin != "" {
				if !s.originAllowed(r, origin) {
					writeErr(w, http.StatusForbidden, "origin not allowed")
					return
				}
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Vary", "Origin")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Ngrok-Skip-Browser-Warning")
				h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE")
				h.Set("Access-Control-Max-Age", "600")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) Close() { s.hub.close() }

// originAllowed: same-origin always; otherwise the configured app origins.
func (s *Server) originAllowed(r *http.Request, origin string) bool {
	if u, err := url.Parse(origin); err == nil && u.Host == r.Host {
		return true
	}
	return slices.Contains(s.cfg.AppOrigins, "*") || slices.Contains(s.cfg.AppOrigins, origin)
}

// returnToAllowed guards links we email: they may only point at a known app.
func (s *Server) returnToAllowed(r *http.Request, returnTo string) bool {
	u, err := url.Parse(returnTo)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return false
	}
	origin := u.Scheme + "://" + u.Host
	if slices.Contains(s.cfg.AppOrigins, origin) {
		return true
	}
	if pu, err := url.Parse(s.cfg.PublicURL); err == nil && pu.Scheme+"://"+pu.Host == origin {
		return true
	}
	// "*" lets any page call the API, but emailed links still need an explicit origin unless it's this host.
	return u.Host == r.Host
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	rp := ""
	if s.cfg.Passkeys != nil {
		rp = s.cfg.Passkeys.RPID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": s.cfg.Name, "version": Version, "email": s.cfg.Mail.Enabled(), "passkeys": s.cfg.Passkeys != nil,
		"rpId": rp, "openSignup": s.cfg.OpenSignup,
	})
}

// static serves the web app with SPA fallback. Hashed assets are cached; the shell is not.
func (s *Server) static(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Clean("/" + r.URL.Path)
		if st, err := os.Stat(filepath.Join(dir, p)); err != nil || st.IsDir() && p != "/" {
			r.URL.Path = "/"
		}
		if strings.HasPrefix(p, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		fs.ServeHTTP(w, r)
	})
}

// ---- helpers ----

type ctxUser struct {
	user  *store.User
	token string
}

type authedHandler func(w http.ResponseWriter, r *http.Request, u ctxUser)

func (s *Server) auth(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			writeErr(w, http.StatusUnauthorized, "sign in required")
			return
		}
		u := s.userForToken(tok)
		if u == nil {
			writeErr(w, http.StatusUnauthorized, "session expired")
			return
		}
		h(w, r, ctxUser{user: u, token: tok})
	}
}

// userForToken returns a copy of the session's user, or nil.
func (s *Server) userForToken(tok string) *store.User {
	var out *store.User
	now := time.Now().UnixMilli()
	s.db.View(func(d *store.Data) {
		sess := d.Sessions[hashToken(tok)]
		if sess == nil || sess.ExpiresAt < now {
			return
		}
		if u := d.Users[sess.UserID]; u != nil {
			c := *u
			out = &c
		}
	})
	return out
}

func (s *Server) newSession(userID string) string {
	tok := randToken(32)
	now := time.Now()
	s.db.Tx(func(d *store.Data) {
		d.Sessions[hashToken(tok)] = &store.Session{UserID: userID, CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(s.cfg.SessionTTL).UnixMilli()}
	})
	return tok
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			return strings.TrimSpace(strings.Split(xff, ",")[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func randToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func newID() string { return randToken(12) }

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

var errInvalidBody = errors.New("invalid request body")

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errInvalidBody
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ---- rate limiting: token bucket per key ----

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu sync.Mutex
	b  map[string]*bucket
}

func newLimiter() *limiter { return &limiter{b: map[string]*bucket{}} }

// allow permits `burst` events, refilling at `per` per hour.
func (l *limiter) allow(key string, burst int, per float64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.b[key]
	if b == nil {
		if len(l.b) > 50_000 {
			l.b = map[string]*bucket{} // crude cap on memory under abuse
		}
		b = &bucket{tokens: float64(burst), last: now}
		l.b[key] = b
	}
	b.tokens = min(float64(burst), b.tokens+now.Sub(b.last).Hours()*per)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
