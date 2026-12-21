package core

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestR7CatalogKeyGoldens(t *testing.T) {
	const poster = "5a0df07e4821111767f45add816ff5395a465dff85e1f22aea04147ccf6ac4d6"
	if got := publicPosterKey(ModeHongguo, "123456789"); got != poster {
		t.Fatalf("poster %s", got)
	}
	for _, tc := range []struct {
		parts []string
		want  string
	}{
		{[]string{"thumb-v1", "hongguo", "poster", "123456789"}, poster},
		{[]string{"", "a\"\\<>&\t中文\n\u2028\u2029", "\xff"}, "abc91cbeeef18fe1ca18097422d6441f67e5a58293a74822ae74eee92b298142"},
		{[]string{"cards-v1", "bili", "scope", strings.Repeat("x", 1100) + "中/"}, "708834eb2d0e4d3f9b8aac4e82564e4dcc51b518431e68c99748622d6fb3004e"},
	} {
		n := len(tc.parts) - 1
		if got := catalogKey(tc.parts...); got != tc.want {
			t.Fatalf("key %s", got)
		}
		if got := catalogKeyBytes(tc.parts[:n], []byte(tc.parts[n])); got != tc.want {
			t.Fatalf("bytes %s", got)
		}
	}
}

func BenchmarkR7PublicPosterKey(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = publicPosterKey(ModeHongguo, "123456789")
	}
}

func TestR7WarmHeaderSkipsPacksButDisplayValidates(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeBili, account: "alice"}
	q := FeedQuery{Channel: "hot"}
	catalogPage(t, e, a, q, "prefer")
	ctx := assetcache.Speculative(t.Context())
	s := e.catalog
	scope := previewScope(a, q.Channel)
	key := feedIdentity(a.mode, canonicalFeed(a.mode, q), scope)
	p, err := s.readManifest(ctx, a.mode, key, scope)
	if err != nil || len(p.Batches) == 0 {
		t.Fatalf("manifest %v %v", p.Batches, err)
	}
	before := s.disk.Stats()
	h, err := e.warmHeader(ctx, a.mode, a, q)
	after := s.disk.Stats()
	if err != nil || len(h.Filters) == 0 || len(h.Items) != 0 || after.Hits-before.Hits != 1 || after.Misses != before.Misses {
		t.Fatalf("header err %v hits %d filters %v", err, after.Hits-before.Hits, h.Filters)
	}
	if !s.disk.Put(p.Batches[0], []byte("wrong pack with a valid store checksum")) {
		t.Fatal("replace")
	}
	if _, err := s.readSnapshot(ctx, a.mode, key, scope); !errors.Is(err, errIncompleteSnapshot) {
		t.Fatal("display accepted a mismatched pack", err)
	}
}

func TestR7CheckpointKeepsSessionAndSuspendCancelsStale(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	e.thumbnails = assetcache.New(filepath.Join(dir, thumbnailStore), assetcache.Policy{Limit: 1 << 20, MaxEntry: 4096, Fresh: 0, Retain: time.Hour})
	defer e.thumbnails.Close()
	c := &Core{env: e}
	scope := newScope(e)
	defer scope.release()
	c.addSession(scope, false)
	key := catalogKey("poster")
	if !e.thumbnails.Put(key, []byte("old")) || !e.catalog.disk.Put(key, []byte("page")) {
		t.Fatal("seed")
	}
	entered, canceled := make(chan struct{}), make(chan struct{})
	if b, err := e.thumbnails.Get(t.Context(), key, func(ctx context.Context) ([]byte, bool, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		return nil, false, ctx.Err()
	}); err != nil || string(b) != "old" {
		t.Fatal("stale", err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh did not start")
	}
	c.CheckpointCaches()
	for _, sub := range []string{thumbnailStore, "catalog-v2"} {
		if _, err := os.Stat(filepath.Join(dir, sub, ".index", "dirty")); !os.IsNotExist(err) {
			t.Fatal("dirty marker", sub, err)
		}
		if _, err := os.Stat(filepath.Join(dir, sub, ".index", "snap")); err != nil {
			t.Fatal("snapshot", sub, err)
		}
	}
	if c.sessionScope(scope.id) != scope {
		t.Fatal("checkpoint dropped playback")
	}
	select {
	case <-canceled:
		t.Fatal("checkpoint acted as suspend")
	default:
	}
	c.Suspend()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("suspend did not cancel refresh")
	}
}

func TestR7HEICVersionAndCanceledWait(t *testing.T) {
	e := &env{thumbnails: newThumbnailStoreWithLimit(t.TempDir(), 1<<20)}
	defer e.thumbnails.Close()
	c := &Core{env: e}
	req := httptest.NewRequest("GET", "/image?format=jpeg", nil)
	base := catalogKey("stable")
	old, current := []byte("old"), []byte("current")
	if !e.thumbnails.Put(heicJPEGKey(base, old), []byte("previous jpeg")) {
		t.Fatal("seed")
	}
	if data, ct := c.maybeTranscodeCachedHEIC(req, base, "image/heic", old); ct != "image/jpeg" || string(data) != "previous jpeg" {
		t.Fatal("derivative miss")
	}
	if data, ct := c.maybeTranscodeCachedHEIC(req, base, "image/heic", current); ct != "image/heic" || string(data) != "current" {
		t.Fatal("stale derivative served")
	}
	for range cap(heicTranscodeSm) {
		heicTranscodeSm <- struct{}{}
	}
	defer func() {
		for range cap(heicTranscodeSm) {
			<-heicTranscodeSm
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, done := make(chan struct{}), make(chan struct{})
	go func() { close(entered); transcodeHEIC(ctx, current); close(done) }()
	<-entered
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled decode waited for semaphore")
	}
}

func TestR7HEICCanceledJoinersDoNotDecodeTwice(t *testing.T) {
	store := newThumbnailStoreWithLimit(t.TempDir(), 1<<20)
	defer store.Close()
	c := &Core{env: &env{thumbnails: store}}
	for range cap(heicTranscodeSm) {
		heicTranscodeSm <- struct{}{}
	}
	defer func() {
		for range cap(heicTranscodeSm) {
			<-heicTranscodeSm
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const readers = 8
	data := []byte("queued source")
	done := make(chan bool, readers)
	for range readers {
		go func() {
			r := httptest.NewRequestWithContext(ctx, "GET", "/image?format=jpeg", nil)
			got, ct := c.maybeTranscodeCachedHEIC(r, "one poster", "image/heic", data)
			done <- ct == "image/heic" && string(got) == string(data)
		}()
	}
	deadline := time.Now().Add(3 * time.Second)
	for store.Stats().Joined != readers-1 {
		if time.Now().After(deadline) {
			t.Fatalf("joiners did not coalesce %+v", store.Stats())
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	for range readers {
		select {
		case ok := <-done:
			if !ok {
				t.Fatal("incorrect fallback")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("joiner started another blocked decode")
		}
	}
	if st := store.Stats(); st.Fetches != 1 || st.Writes != 0 {
		t.Fatalf("duplicate transcode or write %+v", st)
	}
}
