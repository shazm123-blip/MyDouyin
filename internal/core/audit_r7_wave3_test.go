package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestR7CatalogTypedContentKeepsDiskFormatAndExpiry(t *testing.T) {
	type content struct {
		ID    int64
		Parts []string
	}
	// This is the on-disk layout written before contentRecord lost its type parameter.
	type diskRecord struct {
		Saved time.Time
		Value content
	}
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeHongguo, account: "a"}
	now := time.Now().UTC()
	e.catalog.now = func() time.Time { return now }
	key := catalogKey("r7-content", previewScope(a, "discover"), "id")
	const id int64 = 9223372036854775806
	original := diskRecord{now.Add(-50 * time.Second), content{id, []string{"cached"}}}
	raw, err := json.Marshal(original)
	if err != nil || !e.catalog.disk.PutContext(t.Context(), key, raw) {
		t.Fatalf("seed disk record: %v", err)
	}
	calls := 0
	read := func() content {
		t.Helper()
		v, err := catalogContent(t.Context(), e, a, "r7-content", "id", time.Minute, func() (content, error) {
			calls++
			return content{id, []string{"fresh", "private"}}, nil
		}, func(v content) bool { return v.ID == id && len(v.Parts) > 0 }, func(v content) content {
			v.Parts = v.Parts[:1]
			return v
		})
		if err != nil || v.ID != id || len(v.Parts) == 0 {
			t.Fatalf("read content %+v, %v", v, err)
		}
		return v
	}
	v := read()
	if v.Parts[0] != "cached" || calls != 0 {
		t.Fatalf("failed to decode old record: %+v, fetches=%d", v, calls)
	}
	v.Parts[0] = "changed"
	now = now.Add(9 * time.Second)
	if v := read(); v.Parts[0] != "cached" || calls != 0 {
		t.Fatalf("caller mutated cached rows: %+v, fetches=%d", v, calls)
	}
	now = now.Add(time.Second)
	if v := read(); len(v.Parts) != 2 || calls != 1 {
		t.Fatalf("disk read extended lifetime or redacted the live value: %+v, fetches=%d", v, calls)
	}
	want, err := json.Marshal(diskRecord{now, content{id, []string{"fresh"}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.catalog.disk.Get(t.Context(), key, nil)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("persisted projection %s, want %s, error %v", got, want, err)
	}
}

func TestR7CatalogPartialFailure(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeBili, account: "b"}
	fail := errors.New("partial result")
	load := func() (int, error) { return 42, fail }
	accept := func(int) bool { t.Fatal("accepted a partial result"); return true }
	for _, cursor := range []string{"", "next"} {
		want := 0
		if cursor != "" {
			want = 42
		} // Uncached continuations return the adapter result directly.
		got, err := sessionPage(t.Context(), e, ModeBili, a, "search", "id", cursor, time.Minute, load, accept)
		if got != want || err != fail {
			t.Fatalf("cursor %q returned %d, %v, want %d and original error", cursor, got, err, want)
		}
	}
}

func TestR7AdapterCacheLifetimeAndTypedNil(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		disabled := newAdaptCache[int](0)
		disabled.put("x", 1)
		if _, ok := disabled.get("x"); ok {
			t.Fatal("disabled cache retained a value")
		}
		c := newAdaptCacheWithTTL[*SeekPreview](2, 0)
		c.put("empty", nil)
		time.Sleep(4 * time.Minute)
		if v, ok := c.get("empty"); !ok || v != nil {
			t.Fatalf("lost typed nil: %v %v", v, ok)
		}
		c.put("updated", nil)
		time.Sleep(time.Minute)
		if _, ok := c.get("empty"); !ok {
			t.Fatal("adapter expired at the inclusive TTL boundary")
		}
		time.Sleep(time.Nanosecond)
		if _, ok := c.get("empty"); ok {
			t.Fatal("touch extended the default five-minute lifetime")
		}
		p := &SeekPreview{}
		c.put("updated", p)
		time.Sleep(4 * time.Minute)
		if v, ok := c.get("updated"); !ok || v != p {
			t.Fatal("update did not refresh lifetime")
		}
		c.clear()
		if _, ok := c.get("updated"); ok {
			t.Fatal("clear left a retrievable entry")
		}
		custom := newAdaptCacheWithTTL[string](1, 2*time.Hour)
		custom.put("poster", "url")
		time.Sleep(2*time.Hour - time.Second)
		if v, ok := custom.get("poster"); !ok || v != "url" {
			t.Fatal("custom lifetime shortened")
		}
		time.Sleep(time.Second + time.Nanosecond)
		if _, ok := custom.get("poster"); ok {
			t.Fatal("poster outlived custom lifetime")
		}
	})
}

func BenchmarkR7CatalogHotRead(b *testing.B) {
	cache := newCatalogCache(b.TempDir(), defaultSettings.CacheMiB)
	b.Cleanup(cache.disk.Close)
	ctx := b.Context()
	read := func() (int, error) {
		return catalogLoad(ctx, cache, "key", func() time.Duration { return time.Hour }, false, func() bool { return true },
			func() (int, error) { return 42, nil }, func(int) bool { return true }, nil, nil)
	}
	if _, err := read(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if value, err := read(); err != nil || value != 42 {
			b.Fatalf("cached read %d, %v", value, err)
		}
	}
}
