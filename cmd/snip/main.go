// Command snip runs the URL shortener.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/ChumelRamirez/snip/internal/api"
	"github.com/ChumelRamirez/snip/internal/ratelimit"
	"github.com/ChumelRamirez/snip/internal/store"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envFloat(key string, fallback float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil {
		return v
	}
	return fallback
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	port := env("PORT", "8080")
	var st store.Store
	if path := env("DB_PATH", "snip.db"); path == ":memory:" {
		st = store.NewMemory()
	} else {
		sq, err := store.OpenSQLite(path)
		if err != nil {
			return err
		}
		st = sq
	}
	defer st.Close()

	limiter := ratelimit.New(envFloat("RATE_PER_SEC", 1), int(envFloat("RATE_BURST", 10)))
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				limiter.Cleanup(10 * time.Minute)
			}
		}
	}()

	cfg := api.Config{
		BaseURL:    env("BASE_URL", "http://localhost:"+port),
		TrustProxy: os.Getenv("TRUST_PROXY") == "true",
	}
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           api.New(cfg, st, limiter, log).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("snip listening", "addr", srv.Addr, "baseURL", cfg.BaseURL)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
