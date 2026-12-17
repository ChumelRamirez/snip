package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ChumelRamirez/snip/internal/ratelimit"
	"github.com/ChumelRamirez/snip/internal/store"
)

func newTestServer(t *testing.T, limiter *ratelimit.Limiter) (*Server, http.Handler) {
	t.Helper()
	if limiter == nil {
		limiter = ratelimit.New(1000, 1000)
	}
	s := New(Config{BaseURL: "https://sn.ip/"}, store.NewMemory(), limiter, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return s, s.Handler()
}

func call(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateValidation(t *testing.T) {
	_, h := newTestServer(t, nil)
	tests := []struct {
		name, body string
		want       int
	}{
		{"valid", `{"url":"https://go.dev/doc"}`, http.StatusCreated},
		{"custom code", `{"url":"https://go.dev","code":"golang"}`, http.StatusCreated},
		{"taken code", `{"url":"https://go.dev","code":"golang"}`, http.StatusConflict},
		{"bad code", `{"url":"https://go.dev","code":"a b"}`, http.StatusBadRequest},
		{"ftp scheme", `{"url":"ftp://example.com"}`, http.StatusBadRequest},
		{"javascript", `{"url":"javascript:alert(1)"}`, http.StatusBadRequest},
		{"relative", `{"url":"/just/a/path"}`, http.StatusBadRequest},
		{"self link", `{"url":"https://sn.ip/abc"}`, http.StatusBadRequest},
		{"bad expiry", `{"url":"https://go.dev","expiresInHours":-1}`, http.StatusBadRequest},
		{"not json", `url=https://go.dev`, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if rec := call(h, "POST", "/api/links", tc.body); rec.Code != tc.want {
				t.Fatalf("got %d (%s), want %d", rec.Code, rec.Body, tc.want)
			}
		})
	}
}

func TestRedirectCountsClicks(t *testing.T) {
	_, h := newTestServer(t, nil)
	rec := call(h, "POST", "/api/links", `{"url":"https://go.dev/blog"}`)
	var created linkResponse
	json.NewDecoder(rec.Body).Decode(&created)
	if !strings.HasPrefix(created.ShortURL, "https://sn.ip/") {
		t.Fatalf("shortUrl = %q", created.ShortURL)
	}

	for range 3 {
		rec = call(h, "GET", "/"+created.Code, "")
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://go.dev/blog" {
			t.Fatalf("redirect: %d %q", rec.Code, rec.Header().Get("Location"))
		}
	}
	rec = call(h, "GET", "/api/links/"+created.Code, "")
	var stats linkResponse
	json.NewDecoder(rec.Body).Decode(&stats)
	if stats.Clicks != 3 {
		t.Fatalf("clicks = %d, want 3", stats.Clicks)
	}
}

func TestExpiredLinkIsGone(t *testing.T) {
	s, h := newTestServer(t, nil)
	start := time.Now()
	s.now = func() time.Time { return start }
	rec := call(h, "POST", "/api/links", `{"url":"https://go.dev","code":"soon","expiresInHours":1}`)
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	s.now = func() time.Time { return start.Add(2 * time.Hour) }
	if rec := call(h, "GET", "/soon", ""); rec.Code != http.StatusGone {
		t.Fatalf("got %d, want 410", rec.Code)
	}
}

func TestDeleteAndUnknown(t *testing.T) {
	_, h := newTestServer(t, nil)
	call(h, "POST", "/api/links", `{"url":"https://go.dev","code":"temp"}`)
	if rec := call(h, "DELETE", "/api/links/temp", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := call(h, "GET", "/temp", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("after delete: %d", rec.Code)
	}
}

func TestRateLimit(t *testing.T) {
	_, h := newTestServer(t, ratelimit.New(0.5, 2))
	for i := range 2 {
		if rec := call(h, "POST", "/api/links", `{"url":"https://go.dev"}`); rec.Code != http.StatusCreated {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	rec := call(h, "POST", "/api/links", `{"url":"https://go.dev"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "2" {
		t.Fatalf("got %d Retry-After=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Redirects are not limited.
	call(h, "POST", "/api/links", ``)
	if rec := call(h, "GET", "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatal("healthz limited")
	}
}

func TestClientIPIgnoresForwardedHeaderByDefault(t *testing.T) {
	s, _ := newTestServer(t, nil)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:5555"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if ip := s.clientIP(req); ip != "10.0.0.1" {
		t.Fatalf("ip = %s", ip)
	}
	s.cfg.TrustProxy = true
	if ip := s.clientIP(req); ip != "1.2.3.4" {
		t.Fatalf("trusted ip = %s", ip)
	}
}
