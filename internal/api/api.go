// Package api serves the snip HTTP API and redirects.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ChumelRamirez/snip/internal/ratelimit"
	"github.com/ChumelRamirez/snip/internal/shortcode"
	"github.com/ChumelRamirez/snip/internal/store"
)

type Config struct {
	BaseURL    string // public URL short links are built from, e.g. https://sn.ip
	TrustProxy bool   // read the client IP from X-Forwarded-For (only behind a trusted proxy)
}

type Server struct {
	cfg     Config
	store   store.Store
	limiter *ratelimit.Limiter
	log     *slog.Logger
	now     func() time.Time
}

func New(cfg Config, s store.Store, l *ratelimit.Limiter, log *slog.Logger) *Server {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &Server{cfg: cfg, store: s, limiter: l, log: log, now: time.Now}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	// Only link creation is rate limited: it is the endpoint worth abusing.
	mux.Handle("POST /api/links", s.rateLimit(http.HandlerFunc(s.create)))
	mux.HandleFunc("GET /api/links/{code}", s.stats)
	mux.HandleFunc("DELETE /api/links/{code}", s.delete)
	mux.HandleFunc("GET /{code}", s.redirect)
	return mux
}

type createRequest struct {
	URL            string `json:"url"`
	Code           string `json:"code,omitempty"`
	ExpiresInHours int    `json:"expiresInHours,omitempty"`
}

type linkResponse struct {
	store.Link
	ShortURL string `json:"shortUrl"`
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.validateURL(req.URL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Code != "" && !shortcode.ValidCustom(req.Code) {
		writeError(w, http.StatusBadRequest, "code must be 3-32 letters, digits, '-' or '_'")
		return
	}
	if req.ExpiresInHours < 0 || req.ExpiresInHours > 24*365 {
		writeError(w, http.StatusBadRequest, "expiresInHours must be between 0 and 8760")
		return
	}

	link := store.Link{URL: req.URL, CreatedAt: s.now().UTC().Truncate(time.Millisecond)}
	if req.ExpiresInHours > 0 {
		exp := link.CreatedAt.Add(time.Duration(req.ExpiresInHours) * time.Hour)
		link.ExpiresAt = &exp
	}

	if req.Code != "" {
		link.Code = req.Code
		if err := s.store.Create(r.Context(), link); err != nil {
			s.fail(w, err)
			return
		}
	} else if err := s.createRandom(r, &link); err != nil {
		s.fail(w, err)
		return
	}

	resp := linkResponse{Link: link, ShortURL: s.cfg.BaseURL + "/" + link.Code}
	w.Header().Set("Location", "/api/links/"+link.Code)
	writeJSON(w, http.StatusCreated, resp)
}

// createRandom retries on the (very unlikely) chance of a code collision.
func (s *Server) createRandom(r *http.Request, link *store.Link) error {
	var err error
	for range 5 {
		link.Code = shortcode.New()
		if err = s.store.Create(r.Context(), *link); !errors.Is(err, store.ErrCodeTaken) {
			return err
		}
	}
	return err
}

func (s *Server) validateURL(raw string) error {
	if len(raw) > 2048 {
		return errors.New("url is too long")
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must be an absolute http or https URL")
	}
	// Refuse links to ourselves, which could create redirect loops.
	if base, err := url.Parse(s.cfg.BaseURL); err == nil && base.Host != "" && strings.EqualFold(u.Host, base.Host) {
		return errors.New("url cannot point to this shortener")
	}
	return nil
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	link, err := s.store.Get(r.Context(), code)
	if err != nil {
		s.fail(w, err)
		return
	}
	if link.Expired(s.now()) {
		writeError(w, http.StatusGone, "link has expired")
		return
	}
	if _, err := s.store.Hit(r.Context(), code); err != nil {
		s.log.Warn("could not count click", "code", code, "err", err)
	}
	// 302 rather than 301: browsers cache 301s forever, which would hide
	// later clicks from the counter and ignore deletes.
	http.Redirect(w, r, link.URL, http.StatusFound)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	link, err := s.store.Get(r.Context(), r.PathValue("code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, linkResponse{Link: link, ShortURL: s.cfg.BaseURL + "/" + link.Code})
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Delete(r.Context(), r.PathValue("code")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, retry := s.limiter.Allow(s.clientIP(r))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
			writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP uses the left-most X-Forwarded-For entry only when TrustProxy is
// set; otherwise any client could pick its own IP and dodge the limiter.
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

func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrCodeTaken):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
