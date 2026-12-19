package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestEnvAPIBaseConcurrentReadWrite(t *testing.T) {
	e := &env{apiBase: "http://127.0.0.1:43210", token: "tok"}
	scope := newScope(e)
	defer scope.release()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			e.setAPIBase(fmt.Sprintf("http://127.0.0.1:%d", 40000+i))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = e.ImageURL(ModeDouyin, "https://cdn.example/a.jpg")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = scope.Subtitle("vtt", nil)
		}
	}()
	wg.Wait()
}

func TestModeChapterRouteHoldsProfileRLock(t *testing.T) {
	c := &Core{
		env:   &env{apiBase: "http://127.0.0.1:43210", token: "tok"},
		modes: map[Mode]*lazyMode{},
	}
	routes := c.routes()
	c.profileMu.Lock()
	done := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/modes/fanqie/chapter?bookId=1&chapterId=1", nil)
		req.Header.Set("Authorization", "Bearer tok")
		rw := httptest.NewRecorder()
		routes.ServeHTTP(rw, req)
		done <- rw.Code
	}()
	select {
	case code := <-done:
		c.profileMu.Unlock()
		t.Fatalf("modeChapter bypassed profileMu.Lock (status %d)", code)
	case <-time.After(25 * time.Millisecond):
	}
	c.profileMu.Unlock()
	if code := <-done; code == 0 {
		t.Fatal("expected HTTP response")
	}
}

type blockingSearchAdapter struct {
	base
	started chan struct{}
	release chan struct{}
}

func (b *blockingSearchAdapter) Search(ctx context.Context, q, cursor string) (SearchSection, error) {
	close(b.started)
	<-b.release
	return SearchSection{Items: []MediaCard{}}, nil
}

func TestSearchDoesNotHoldProfileMuDuringNetworkIO(t *testing.T) {
	fake := &blockingSearchAdapter{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	c := &Core{
		env:   &env{apiBase: "http://127.0.0.1:43210", token: "tok"},
		modes: map[Mode]*lazyMode{ModeDouyin: {a: fake}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan SearchSection, 1)
	go func() {
		done <- c.searchMode(ctx, ModeDouyin, "test", "")
	}()
	<-fake.started
	if !c.profileMu.TryLock() {
		close(fake.release)
		t.Fatal("searchMode held profileMu while adapter Search was in flight")
	}
	c.profileMu.Unlock()
	// Wait for ctx timeout while adapter Search is still blocked.
	<-done
	if !c.profileMu.TryLock() {
		close(fake.release)
		t.Fatal("searchMode held profileMu after request context timed out")
	}
	c.profileMu.Unlock()
	close(fake.release)
}
