package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ChumelRamirez/snip/internal/store"
)

// Both implementations must behave the same, so they share one test suite.
func implementations(t *testing.T) map[string]store.Store {
	sq, err := store.OpenSQLite(filepath.Join(t.TempDir(), "links.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sq.Close() })
	return map[string]store.Store{"memory": store.NewMemory(), "sqlite": sq}
}

func TestStores(t *testing.T) {
	for name, s := range implementations(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			exp := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			l := store.Link{Code: "abc", URL: "https://go.dev", CreatedAt: time.Now().UTC().Truncate(time.Millisecond), ExpiresAt: &exp}

			if err := s.Create(ctx, l); err != nil {
				t.Fatal(err)
			}
			if err := s.Create(ctx, l); !errors.Is(err, store.ErrCodeTaken) {
				t.Fatalf("duplicate: got %v", err)
			}
			got, err := s.Get(ctx, "abc")
			if err != nil || got.URL != l.URL || !got.ExpiresAt.Equal(exp) || !got.CreatedAt.Equal(l.CreatedAt) {
				t.Fatalf("get: %+v %v", got, err)
			}

			var wg sync.WaitGroup
			for range 20 {
				wg.Add(1)
				go func() { defer wg.Done(); s.Hit(ctx, "abc") }()
			}
			wg.Wait()
			if got, _ := s.Get(ctx, "abc"); got.Clicks != 20 {
				t.Fatalf("clicks = %d, want 20", got.Clicks)
			}

			if _, err := s.Hit(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("hit missing: %v", err)
			}
			if err := s.Delete(ctx, "abc"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(ctx, "abc"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("after delete: %v", err)
			}
		})
	}
}
