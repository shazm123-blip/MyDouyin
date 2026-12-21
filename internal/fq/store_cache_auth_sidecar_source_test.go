// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoreAtomicBookmarksAndExportImportMerge(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	now := base

	st, err := NewStore(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddToShelf(ShelfItem{BookID: "b1", Title: "书一", Author: "甲"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, shelfFileName))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("shelf file mode = %o, want 0600", perm)
		}
	}

	now = base.Add(time.Minute)
	if _, err := st.SetProgress(ShelfItem{BookID: "b1", LastItemID: "c5", LastTitle: "第五章", LastOrder: 5, ParagraphIndex: 12}); err != nil {
		t.Fatal(err)
	}
	bm, err := st.AddBookmark(Bookmark{BookID: "b1", ItemID: "c5", ParagraphIndex: 12, Snippet: "关键伏笔", Note: "记住"})
	if err != nil || bm.ID == "" {
		t.Fatalf("AddBookmark failed: bm=%+v err=%v", bm, err)
	}

	exported, err := st.ExportJSON()
	if err != nil {
		t.Fatal(err)
	}

	// Build a second store with one older and one newer entry for merge verification.
	dir2 := t.TempDir()
	st2, err := NewStore(dir2, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	now = base.Add(10 * time.Minute)
	if _, err := st2.AddToShelf(ShelfItem{BookID: "b1", Title: "书一（更新）", LastItemID: "c9", LastOrder: 9}); err != nil {
		t.Fatal(err)
	}
	// Importing older b1 from exported should NOT overwrite newer b1 in st2,
	// while new bookmark bm SHOULD be imported.
	nItems, nBms, err := st2.ImportJSON(exported)
	if err != nil {
		t.Fatal(err)
	}
	if nItems != 0 || nBms != 1 {
		t.Fatalf("import counts = (%d, %d), want (0, 1)", nItems, nBms)
	}
	gotB1, _ := st2.GetShelfItem("", "b1")
	if gotB1.LastItemID != "c9" {
		t.Fatalf("older import overwrote newer progress: %+v", gotB1)
	}

	// Remove from shelf preserves recent reading history.
	if err := st.RemoveFromShelf("", "b1"); err != nil {
		t.Fatal(err)
	}
	if len(st.ListShelf()) != 0 {
		t.Fatalf("expected empty shelf after removal")
	}
	if rec := st.ListRecent(10); len(rec) != 1 || rec[0].BookID != "b1" {
		t.Fatalf("expected b1 preserved in ListRecent, got %+v", rec)
	}

	if err := st.DeleteBookmark(bm.ID); err != nil {
		t.Fatal(err)
	}
	if len(st.ListBookmarks("", "b1")) != 0 {
		t.Fatal("expected bookmark deleted")
	}

	// Reload from disk.
	reloaded, err := NewStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.ListRecent(10)) != 1 {
		t.Fatal("reloaded store lost recent history")
	}

	// Invalid schema version rejected.
	if _, _, err := st.ImportJSON([]byte(`{"version":99,"items":[]}`)); err == nil {
		t.Fatal("expected unsupported version error")
	}

	// Files users pick by mistake (#341) say so instead of importing nothing.
	for name, raw := range map[string]string{
		"book source export": `{"version":1,"sources":[{"id":"s","name":"S","base_url":"https://s.example"}]}`,
		"single book source": `{"id":"s","name":"S","base_url":"https://s.example"}`,
		"novel text json":    `{"title":"书名","chapters":[{"title":"第一章","content":"正文"}]}`,
		"json array":         `[{"bookSourceName":"S"}]`,
		"not json":           "第一章 正文",
	} {
		if _, _, err := st.ImportJSON([]byte(raw)); !errors.Is(err, ErrNotShelfBackup) {
			t.Errorf("%s: err = %v, want ErrNotShelfBackup", name, err)
		}
	}
	if _, _, err := st.ImportJSON([]byte(`{"version":1,"items":null}`)); err != nil {
		t.Fatalf("empty shelf backup rejected: %v", err)
	}
	if _, _, err := st.ImportJSON(make([]byte, maxShelfImportSize+1)); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized import: err = %v, want ErrPayloadTooLarge", err)
	}
}

func TestDiskCacheLRUEvictionPathTraversalAndInBookSearch(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	// Measure one encoded chapter size so we set a tight 2.5x limit.
	sample := &ChapterContent{
		BookID:     "7001",
		ItemID:     "1",
		Title:      "第一章",
		Order:      1,
		Paragraphs: []string{strings.Repeat("风起云涌", 50) + " 特殊关键词 " + strings.Repeat("云淡风轻", 20)},
	}
	raw, _ := json.Marshal(sample)
	limit := int64(len(raw)*2 + len(raw)/2)

	c, err := NewDiskCache(dir, limit, DefaultDirectoryTTL, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}

	// Path traversal rejected strictly on built-in IDs.
	for _, bad := range []string{"", "../secret", "a/b", `a\b`, "bad\x00id", "123.json"} {
		if err := c.PutChapter("", bad, "1", sample); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("bookID %q: got err=%v, want ErrInvalidID", bad, err)
		}
		if err := c.PutChapter("", "7001", bad, sample); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("itemID %q: got err=%v, want ErrInvalidID", bad, err)
		}
	}

	// Custom source non-alphanumeric ID hashes safely to sha256 without error (unless containing '..').
	if err := c.PutChapter("my_src", "novel:abc?id=1", "ch:1", sample); err != nil {
		t.Fatalf("custom source sha256 key failed: %v", err)
	}
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}

	// Write c1 (t=0), c2 (t=1), touch c1 (t=2), write c3 (t=3) -> c2 must be evicted, c1 & c3 kept.
	c1 := *sample
	c2 := *sample
	c2.ItemID, c2.Order, c2.Title = "2", 2, "第二章"
	c3 := *sample
	c3.ItemID, c3.Order, c3.Title = "3", 3, "第三章"
	c3.Paragraphs = []string{strings.Repeat("云海翻腾", 50) + " 第三章特殊关键词 " + strings.Repeat("山高水长", 20)}

	if err := c.PutChapter("", "7001", "1", &c1); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := c.PutChapter("", "7001", "2", &c2); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if _, ok, err := c.GetChapter("", "7001", "1"); err != nil || !ok {
		t.Fatalf("expected c1 hit: ok=%v err=%v", ok, err)
	}
	now = now.Add(time.Second)
	if err := c.PutChapter("", "7001", "3", &c3); err != nil {
		t.Fatal(err)
	}

	if _, ok, _ := c.GetChapter("", "7001", "2"); ok {
		t.Fatal("expected c2 (LRU) to be evicted")
	}
	if _, ok, _ := c.GetChapter("", "7001", "1"); !ok {
		t.Fatal("expected touched c1 to survive LRU eviction")
	}
	if _, ok, _ := c.GetChapter("", "7001", "3"); !ok {
		t.Fatal("expected newest c3 to survive")
	}
	st := c.Stats()
	if !st.Enabled || st.Files != 2 || st.Bytes > limit {
		t.Fatalf("unexpected cache stats: %+v (limit=%d)", st, limit)
	}

	// In-book search across cached chapters via Service.
	svc := &Service{cache: c}
	hits, err := svc.SearchCachedBook("", "7001", "特殊关键词", 10)
	if err != nil || len(hits) != 2 || hits[0].ItemID != "1" || hits[1].ItemID != "3" {
		t.Fatalf("SearchCachedBook = %+v, err=%v", hits, err)
	}

	// CacheLimitMB == 0 disables disk cache.
	disabledCfg := DefaultConfig(t.TempDir())
	disabledCfg.CacheLimitMB = 0
	disabledCfg.DisableOHG = true
	dsvc, err := NewService(disabledCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer dsvc.Close()
	if dsvc.CacheStats().Enabled {
		t.Fatal("expected CacheLimitMB=0 to disable disk cache")
	}
}

func TestAuthCookieValidationSecretStoreAndVerify(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/reader/user/info" {
			http.NotFound(w, r)
			return
		}
		if mode == "expired" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Cookie"), "sessionid=tok123") {
			t.Errorf("missing cookie header: %q", r.Header.Get("Cookie"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"user_id":    "u888",
				"nickname":   "书虫一号",
				"avatar_url": "https://img/u.png",
				"is_vip":     true,
			},
		})
	}))
	defer srv.Close()

	secrets := NewMemorySecretStore()
	am, err := NewAuthManager(secrets, srv.Client(), nil, srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Reject CRLF / control chars / non-ASCII / zero allowlisted cookies.
	for _, bad := range []string{
		"sessionid=abc\r\nX-Injected: 1",
		"sessionid=abc\nfoo=bar",
		"sessionid=中文",
		"unknown_cookie=123",
		"",
	} {
		if _, err := am.SetCookieString(bad); !errors.Is(err, ErrInvalidCookie) {
			t.Fatalf("cookie %q: got err=%v, want ErrInvalidCookie", bad, err)
		}
	}

	status, err := am.SetCookieString("Cookie: sid_tt=s1; evil=dropme; sessionid=tok123")
	if err != nil {
		t.Fatal(err)
	}
	if !status.Authenticated || status.CookieCount != 2 {
		t.Fatalf("unexpected status: %+v", status)
	}
	if hdr := am.CookieHeader(); hdr != "sessionid=tok123; sid_tt=s1" {
		t.Fatalf("unexpected header: %q", hdr)
	}
	// Verify Status JSON never leaks raw secret values.
	statusJSON, _ := json.Marshal(status)
	if strings.Contains(string(statusJSON), "tok123") || strings.Contains(string(statusJSON), "s1") {
		t.Fatalf("AuthStatus leaked cookie value: %s", string(statusJSON))
	}

	verified, err := am.VerifyWebSession(context.Background())
	if err != nil || verified.Nickname != "书虫一号" || !verified.IsVIP || verified.UserID != "u888" {
		t.Fatalf("VerifyWebSession failed: status=%+v err=%v", verified, err)
	}

	// Reload from same SecretStore.
	reloaded, err := NewAuthManager(secrets, srv.Client(), nil, srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Status().Nickname != "书虫一号" {
		t.Fatalf("reloaded auth status lost user info: %+v", reloaded.Status())
	}

	// 401 marks session expired and stops sending cookies.
	mode = "expired"
	expStatus, err := reloaded.VerifyWebSession(context.Background())
	if !errors.Is(err, ErrSessionExpired) || !expStatus.Expired || expStatus.Authenticated {
		t.Fatalf("expected expired status: status=%+v err=%v", expStatus, err)
	}
	if reloaded.CookieHeader() != "" {
		t.Fatal("expired session must not emit CookieHeader")
	}

	if err := reloaded.Clear(); err != nil {
		t.Fatal(err)
	}
	if reloaded.Status().CookieCount != 0 {
		t.Fatal("Clear did not remove cookies")
	}
}

type failingSecretStore struct {
	err error
}

func (f failingSecretStore) Get(string) (string, error) { return "", f.err }
func (f failingSecretStore) Set(string, string) error   { return f.err }
func (f failingSecretStore) Delete(string) error        { return f.err }

func TestAuthCommaCookiesAnonSessionStoreErrAndVerifyTOCTOU(t *testing.T) {
	// Non-ErrSecretNotFound Get errors are propagated.
	sentinel := errors.New("keychain locked")
	if _, err := NewAuthManager(failingSecretStore{err: sentinel}, nil, nil, "", "", nil); !errors.Is(err, sentinel) {
		t.Fatalf("expected secret store error propagated, got %v", err)
	}

	// Commas allowed in ByteDance cookie values; semicolons still split/blocked.
	secrets := NewMemorySecretStore()
	am, err := NewAuthManager(secrets, nil, nil, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := am.SetCookieString("passport_auth_status=abc123,def456; sessionid=tok1")
	if err != nil || !st.Authenticated || st.CookieCount != 2 {
		t.Fatalf("expected comma cookie accepted with sessionid: st=%+v err=%v", st, err)
	}
	if _, err := am.SetCookies(map[string]string{"sessionid": "bad;injected=1"}); !errors.Is(err, ErrInvalidCookie) {
		t.Fatalf("expected semicolon injection rejected, got %v", err)
	}

	// Anonymous cookies alone must NOT mark Authenticated: true.
	stAnon, err := am.SetCookieString("ttwid=anon1; passport_csrf_token=csrf1; passport_auth_status=a,b")
	if err != nil {
		t.Fatalf("SetCookieString(anon) unexpected err: %v", err)
	}
	if stAnon.Authenticated || stAnon.Expired || stAnon.CookieCount != 3 {
		t.Fatalf("anonymous cookies should not authenticate: %+v", stAnon)
	}
	if am.CookieHeader() != "" {
		t.Fatalf("anonymous cookies should not emit CookieHeader: %q", am.CookieHeader())
	}
	if _, err := am.VerifyWebSession(context.Background()); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("VerifyWebSession on anonymous cookies: got %v, want ErrSessionExpired", err)
	}

	// VerifyWebSession TOCTOU: concurrent Clear() must not be overwritten.
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var respMode atomic.Value
	respMode.Store("ok-user1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		switch respMode.Load().(string) {
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"user_id": "u1", "nickname": "旧用户", "is_vip": true},
			})
		}
	}))
	defer srv.Close()

	secrets2 := NewMemorySecretStore()
	am2, err := NewAuthManager(secrets2, srv.Client(), nil, srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := am2.SetCookieString("sessionid=old"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = am2.VerifyWebSession(context.Background())
	}()
	<-started
	if err := am2.Clear(); err != nil {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if cur := am2.Status(); cur.Authenticated || cur.CookieCount != 0 || cur.UserID != "" || cur.Nickname != "" {
		t.Fatalf("stale VerifyWebSession resurrected cleared session: %+v", cur)
	}
	if _, err := secrets2.Get(authSecretKey); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("stale VerifyWebSession persisted cleared session back to SecretStore: err=%v", err)
	}

	// Concurrent SetCookies(user2) while VerifyWebSession(user1) returns 200.
	release = make(chan struct{})
	if _, err := am2.SetCookieString("sessionid=user1"); err != nil {
		t.Fatal(err)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = am2.VerifyWebSession(context.Background())
	}()
	<-started
	if _, err := am2.SetCookieString("sessionid=user2"); err != nil {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if cur := am2.Status(); !cur.Authenticated || cur.UserID != "" || cur.Nickname != "" {
		t.Fatalf("stale VerifyWebSession stamped old user metadata onto new session: %+v", cur)
	}

	// Concurrent SetCookies(user3) while VerifyWebSession(user2) returns 401.
	respMode.Store("401")
	release = make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = am2.VerifyWebSession(context.Background())
	}()
	<-started
	if _, err := am2.SetCookieString("sessionid=user3"); err != nil {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if cur := am2.Status(); !cur.Authenticated || cur.Expired || am2.CookieHeader() != "sessionid=user3" {
		t.Fatalf("stale 401 expired newer session: status=%+v hdr=%q", cur, am2.CookieHeader())
	}
}

func TestCacheCollisionFreeSegmentsAndStaleOversizeRemoval(t *testing.T) {
	pairs := [][2]string{
		{"a", "b_c"},
		{"a_b", "c"},
		{"fanqie", "src_a_b"},
		{"a", "b"},
		{"fanqie", "b_dir"},
		{"fanqie", "dir"},
		{"fanqie", "b_b_dir"},
		{"fanqie", "s_deadbeef"},
		{"fanqie", "fonts"},
		{"fanqie", "b_fonts"},
	}
	seen := make(map[string][2]string, len(pairs))
	for _, p := range pairs {
		seg, err := safeBookSegment(p[0], p[1])
		if err != nil {
			t.Fatalf("safeBookSegment(%q, %q) err: %v", p[0], p[1], err)
		}
		if prev, dup := seen[seg]; dup {
			t.Fatalf("collision: %v and %v both produced %q", prev, p, seg)
		}
		seen[seg] = p
	}
	i1, _ := safeItemSegment("a", "ch:1")
	i2, _ := safeItemSegment("a", i1)
	if i1 == i2 {
		t.Fatalf("safeItemSegment hash collision on %q", i1)
	}

	// Updating cached entry with payload > limitBytes deletes stale old entry.
	c, err := NewDiskCache(t.TempDir(), 512, DefaultDirectoryTTL, nil)
	if err != nil {
		t.Fatal(err)
	}
	small := &ChapterContent{BookID: "1", ItemID: "1", Title: "old", Paragraphs: []string{"short"}}
	if err := c.PutChapter("", "1", "1", small); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Files != 1 || st.Bytes == 0 {
		t.Fatalf("expected 1 cached file, got %+v", st)
	}
	oversize := &ChapterContent{BookID: "1", ItemID: "1", Title: "new", Paragraphs: []string{strings.Repeat("A", 1024)}}
	if err := c.PutChapter("", "1", "1", oversize); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := c.GetChapter("", "1", "1"); err != nil || ok {
		t.Fatalf("stale entry survived oversize update: ok=%v err=%v", ok, err)
	}
	if st := c.Stats(); st.Files != 0 || st.Bytes != 0 {
		t.Fatalf("cache stats not updated after oversize removal: %+v", st)
	}

	// Failed writeFileAtomic must not drop existing tracked entry.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := c.PutChapter("", "1", "1", small); err != nil {
			t.Fatal(err)
		}
		before := c.Stats()
		bookDir := filepath.Join(c.root, "1")
		if err := os.Chmod(bookDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(bookDir, 0o700) }()
		updated := &ChapterContent{BookID: "1", ItemID: "1", Title: "v2", Paragraphs: []string{"shorter"}}
		if err := c.PutChapter("", "1", "1", updated); err == nil {
			t.Fatal("expected write error on read-only book dir")
		}
		after := c.Stats()
		if after.Files != before.Files || after.Bytes != before.Bytes {
			t.Fatalf("cache accounting drifted on write failure: before=%+v after=%+v", before, after)
		}
	}
}
