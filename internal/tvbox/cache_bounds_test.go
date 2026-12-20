package tvbox

import (
	"fmt"
	"testing"
	"time"
)

func TestPruneDeadlineMapBoundsHostMaps(t *testing.T) {
	now := time.Now()
	m := map[string]time.Time{}
	for i := range 300 {
		host := fmt.Sprintf("host-%d.example.com", i)
		if i < 50 {
			m[host] = now.Add(-time.Minute) // expired
		} else {
			m[host] = now.Add(time.Duration(i) * time.Second)
		}
	}
	pruneDeadlineMap(m, 256, now)
	if len(m) != 250 {
		t.Fatalf("expected 50 expired entries pruned leaving 250, got %d", len(m))
	}
	// Fill above 256 with all non-expired entries: earliest deadline must be evicted.
	for i := 300; i < 310; i++ {
		pruneDeadlineMap(m, 256, now)
		m[fmt.Sprintf("host-%d.example.com", i)] = now.Add(time.Duration(i) * time.Second)
	}
	if len(m) > 256 {
		t.Fatalf("deadline map exceeded cap 256: got %d", len(m))
	}
	if _, stillHasEarliest := m["host-50.example.com"]; stillHasEarliest {
		t.Fatal("expected earliest non-expired deadline to be evicted")
	}
}
