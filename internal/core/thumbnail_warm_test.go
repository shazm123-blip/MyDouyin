package core

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVideoThumbnailWarmReceipt(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	for _, tc := range []struct {
		mode    Mode
		id, raw string
	}{
		{ModeBili, testBV, archive}, {ModeYouTube, testYT, artwork},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			src := &thumbnailSource{data: sampleThumb(t, 640, 360)}
			old := constructors[tc.mode]
			constructors[tc.mode] = func(*env) (adapter, error) { return src, nil }
			t.Cleanup(func() { constructors[tc.mode] = old })
			c := startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{tc.mode}})
			raw := c.env.coverURL(tc.mode, tc.id, tc.raw)
			u, err := url.Parse(raw)
			if err != nil || u.Query().Get("cache") != thumbnailStore {
				t.Fatal("fixture", err)
			}
			key := u.Query().Get("ck")
			warm := raw + "&prefetch=1&warm=1"
			check := func(target string, status int, want []byte) {
				t.Helper()
				res, data := coverBytes(t, c, target, "image/jpeg")
				if res.StatusCode != status || !bytes.Equal(data, want) {
					t.Fatalf("got %d, %d B, want %d, %d B", res.StatusCode, len(data), status, len(want))
				}
			}
			check(strings.Replace(warm, key, strings.Repeat("0", 64), 1), http.StatusBadRequest, nil)
			check(warm+"&preview=1&repair=1", http.StatusNotFound, nil)
			if src.hits.Load() != 0 {
				t.Fatal("local or invalid request hit provider")
			}
			store := c.env.thumbnails
			store.Resize(4096)
			check(warm, http.StatusTooManyRequests, []byte("quota"))
			if src.hits.Load() != 0 {
				t.Fatal("full store fetched")
			}
			store.Resize(32 << 20)
			check(warm, 200, []byte("ok"))
			check(warm, 200, []byte("ok"))
			if st := store.Stats(); !store.Fresh(key) || st.Writes != 1 || st.Fetches != 1 || st.Hits != 0 || st.Unused == 0 {
				t.Fatalf("receipt %+v", st)
			}
			check(raw+"&warm=1", 200, src.data)
			check(raw+"&prefetch=1", 200, src.data)
			if st := store.Stats(); st.Promoted != 1 || st.Fetches != 1 || st.Hits != 2 || st.Unused != 0 {
				t.Fatalf("visible %+v", st)
			}
			// The OS can purge the file while its index entry is still fresh.
			path := filepath.Join(c.env.cacheDir, thumbnailStore, key[:2], key)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			check(warm, 200, []byte("ok"))
			if src.hits.Load() != 2 {
				t.Fatal("warm receipt credited a missing file")
			}
			check(raw+"&preview=1", 200, src.data)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, info.Size()-1); err != nil {
				t.Fatal(err)
			}
			check(warm, 200, []byte("ok"))
			check(raw+"&preview=1", 200, src.data)
			if src.hits.Load() != 3 {
				t.Fatal("truncated cover was not repaired exactly once")
			}
			if p := c.cacheUsageSnapshot(); p["thumbnailPrefetchWrites"] != 3 ||
				p["thumbnailPrefetchConsumed"] != 3 || p["thumbnailPrefetchQuotaSkips"] != 1 {
				t.Fatal(p)
			}
		})
	}
}

func TestVideoThumbnailWarmRejectsUnstoredPlaceholder(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	src := &thumbnailSource{data: sampleThumb(t, 120, 90)}
	old := constructors[ModeYouTube]
	constructors[ModeYouTube] = func(*env) (adapter, error) { return src, nil }
	t.Cleanup(func() { constructors[ModeYouTube] = old })
	c := startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{ModeYouTube}})
	raw := c.env.coverURL(ModeYouTube, testYT, artwork)
	res, data := coverBytes(t, c, raw+"&prefetch=1&warm=1", "image/jpeg")
	if res.StatusCode != http.StatusConflict || string(data) != "not-stored" || c.env.thumbnails.Stats().Writes != 0 {
		t.Fatalf("placeholder counted as ready: %d, %d bytes", res.StatusCode, len(data))
	}
}
