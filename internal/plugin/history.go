package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"douyin/internal/atomicfile"
)

const (
	maxHistoryEntries   = 300
	historySaveDebounce = 1500 * time.Millisecond
)

// HistoryStore is a thread-safe JSON watch-history store persisted on disk or
// kept in memory when path == "".
type HistoryStore struct {
	mu      sync.Mutex
	saveMu  sync.Mutex
	path    string
	entries []HistoryEntry
	dirty   bool
	timer   *time.Timer
}

func NewHistoryStore(path string) (*HistoryStore, error) {
	path = strings.TrimSpace(path)
	s := &HistoryStore{path: path}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return s, nil
	}
	var list []HistoryEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	for _, e := range list {
		if strings.TrimSpace(e.VariantID) != "" {
			s.entries = append(s.entries, e)
		}
	}
	sortAndCapHistory(&s.entries)
	return s, nil
}

func (s *HistoryStore) List() []HistoryEntry {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HistoryEntry, len(s.entries))
	copy(out, s.entries)
	return out
}

func (s *HistoryStore) Get(variantID string) (HistoryEntry, bool) {
	if s == nil {
		return HistoryEntry{}, false
	}
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return HistoryEntry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.VariantID == variantID {
			return e, true
		}
	}
	return HistoryEntry{}, false
}

func (s *HistoryStore) Put(e HistoryEntry) {
	if s == nil {
		return
	}
	e.VariantID = strings.TrimSpace(e.VariantID)
	if e.VariantID == "" {
		return
	}
	if e.UpdatedAt.IsZero() {
		e.UpdatedAt = time.Now().UTC()
	}
	s.mu.Lock()
	replaced := false
	for i := range s.entries {
		if s.entries[i].VariantID == e.VariantID {
			s.entries[i] = e
			replaced = true
			break
		}
	}
	if !replaced {
		s.entries = append(s.entries, e)
	}
	sortAndCapHistory(&s.entries)
	s.scheduleSaveLocked()
	s.mu.Unlock()
}

func (s *HistoryStore) Remove(variantID string) {
	if s == nil {
		return
	}
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return
	}
	s.mu.Lock()
	n := 0
	for _, e := range s.entries {
		if e.VariantID != variantID {
			s.entries[n] = e
			n++
		}
	}
	if n == len(s.entries) {
		s.mu.Unlock()
		return
	}
	s.entries = s.entries[:n]
	s.dirty = true
	s.mu.Unlock()
	_ = s.Flush()
}

func (s *HistoryStore) scheduleSaveLocked() {
	s.dirty = true
	if s.path == "" {
		return
	}
	if s.timer != nil {
		s.timer.Reset(historySaveDebounce)
		return
	}
	s.timer = time.AfterFunc(historySaveDebounce, func() {
		_ = s.Flush()
	})
}

func (s *HistoryStore) Flush() error {
	if s == nil || s.path == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	snap := make([]HistoryEntry, len(s.entries))
	copy(snap, s.entries)
	s.dirty = false
	s.mu.Unlock()

	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	if err := writeFileAtomic0600(s.path, raw); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func sortAndCapHistory(entries *[]HistoryEntry) {
	list := *entries
	slices.SortStableFunc(list, func(a, b HistoryEntry) int {
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	if len(list) > maxHistoryEntries {
		list = list[:maxHistoryEntries]
	}
	*entries = list
}

func writeFileAtomic0600(path string, data []byte) error {
	if path == "" {
		return nil
	}
	return atomicfile.Write(path, data, 0o600)
}
