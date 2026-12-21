package tvbox

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreFlushSkipsCleanStateAndFavorites(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)

	// Flush on a completely clean store should not write state or favorites files.
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{stateFile, favoritesFile, historyFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("clean Flush unexpectedly wrote %s (err=%v)", name, err)
		}
	}

	// Saving history only + Flush should write only historyFile, leaving state/favorites untouched.
	if err := s.SaveHistory(HistoryEntry{SiteKey: "k", VodID: "v1", Title: "Movie"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, historyFile)); err != nil {
		t.Fatalf("historyFile missing after Flush: %v", err)
	}
	for _, name := range []string{stateFile, favoritesFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("history-only Flush unexpectedly wrote %s", name)
		}
	}

	// Mutating state writes stateFile immediately; a subsequent Flush must not rewrite it.
	if _, err := s.SetTMDBKey("tmdb-key-1"); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, stateFile)
	oldTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(statePath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("clean Flush rewrote %s (mtime=%v, want %v)", stateFile, info.ModTime(), oldTime)
	}
}

func TestClientCloseIdleConnectionsCoversDirectAndCompanion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(Config{})
	// Safe before companion is initialized.
	c.CloseIdleConnections()
	if c.comp.Load() != nil {
		t.Fatal("CloseIdleConnections should not initialize companion")
	}

	// Issue a request through directTr and companion httpClient, then close idle connections.
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	resp, err := c.directTr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	comp := c.companion()
	resp2, err := comp.httpClient.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()

	c.CloseIdleConnections()
}

func TestEveryfilmCacheOldestExpiryEviction(t *testing.T) {
	resetEveryfilmCache(t)
	for i := range everyfilmMaxKeys {
		everyfilmCache.SetWithTTL(
			fmt.Sprintf("film-%03d||false", i),
			&EveryfilmMeta{Title: fmt.Sprintf("Film %d", i)},
			time.Duration(i+1)*time.Minute,
		)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/search":
			_, _ = w.Write([]byte(`{"results":{"media":[{"id":"u-new","type":"movie","display_title":"New Film","original_title":"New Film","original_release_date":"2026-01-01"}]}}`))
		case "/api/v1/media/u-new":
			_, _ = w.Write([]byte(`{"id":"u-new","type":"movie","original_title":"New Film","original_release_date":"2026-01-01"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	setBase(t, &everyfilmBase, srv.URL)

	c := New(Config{ProxyMode: ProxyDirect})
	if _, err := c.LookupEveryfilm(t.Context(), "New Film", "2026", false); err != nil {
		t.Fatal(err)
	}

	if everyfilmCache.Len() != everyfilmMaxKeys {
		t.Fatalf("everyfilmCache len = %d, want %d", everyfilmCache.Len(), everyfilmMaxKeys)
	}
	if _, ok := everyfilmCache.Get("film-000||false"); ok {
		t.Fatal("expected earliest-expiring film-000 to be evicted")
	}
	if _, ok := everyfilmCache.Get("film-001||false"); !ok {
		t.Fatal("expected film-001 to remain cached")
	}
}
