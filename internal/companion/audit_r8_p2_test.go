package companion

import (
	"testing"
	"time"
)

func TestForgetClearsGrants(t *testing.T) {
	s := NewServer(ServerConfig{StateDir: t.TempDir()}, Handlers{})
	s.mu.Lock()
	s.state.Devices["tv-1"] = Device{ID: "tv-1", Name: "TV", Key: "00112233"}
	s.grants["tv-1"] = map[int]time.Time{9978: time.Now().Add(time.Hour)}
	s.mu.Unlock()

	if err := s.Forget("tv-1"); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	s.mu.Lock()
	_, hasGrants := s.grants["tv-1"]
	s.mu.Unlock()
	if hasGrants {
		t.Fatal("Forget left stale grants for tv-1")
	}
}
