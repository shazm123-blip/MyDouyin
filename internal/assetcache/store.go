// Package assetcache stores immutable, validated public bytes in one local pool.
// Callers own identity, authorization and decoding. A Store exclusively owns its directory.
package assetcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"douyin/internal/atomicfile"
)

type Policy struct {
	Limit, MaxEntry int64
	Fresh, Retain   time.Duration
}

type preloadKey struct{}

// Speculative reads do not promote unused objects, even after a process restart.
func Speculative(ctx context.Context) context.Context {
	return context.WithValue(ctx, preloadKey{}, true)
}
func IsSpeculative(ctx context.Context) bool { return ctx.Value(preloadKey{}) == true }

type Stats struct {
	WrittenBytes                                                         int64 // successful file payloads including the checksum, excluding filesystem metadata
	Unused, Promoted, Skipped                                            int64
	Preloaded, WarmHits                                                  int64
	Hits, Stale, Misses, Joined, Fetches, Writes, Evictions, WriteErrors int64
	Used, Limit                                                          int64
}

type entry struct {
	unused      bool
	size        int64
	saved, used time.Time
}

type flight struct {
	unused  bool
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	data    []byte
	err     error
}

type Store struct {
	dir        string
	policy     Policy
	now        func() time.Time
	mu         sync.Mutex
	index      map[string]entry
	indexed    bool
	stats      Stats
	pending    map[string]*flight
	warm       map[string][]byte
	generation uint64
	closed     bool
	wg         sync.WaitGroup
}

func New(dir string, policy Policy) *Store {
	return &Store{dir: dir, policy: policy, now: time.Now, stats: Stats{Limit: policy.Limit}, pending: make(map[string]*flight)}
}

func valid(key string) bool {
	if len(key) != 64 || strings.ToLower(key) != key {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// Reserve at least one filesystem block per item, including the checksum.
func charge(n int64) int64 { return (n + 4095) &^ 4095 }

func (s *Store) initLocked() bool {
	if s.indexed {
		return true
	}
	if s.dir == "" || s.policy.Limit <= 0 {
		return false
	}
	files, err := os.ReadDir(s.dir)
	if err != nil && !os.IsNotExist(err) {
		return false
	}
	index := make(map[string]entry)
	var total, unused int64
	for _, f := range files {
		name, speculative := strings.CutPrefix(f.Name(), "p-")
		if f.IsDir() {
			continue
		}
		if !valid(name) {
			if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
				if err := os.Remove(filepath.Join(s.dir, f.Name())); err != nil && !os.IsNotExist(err) {
					return false
				}
			}
			continue
		}
		info, err := f.Info()
		if err != nil {
			return false
		}
		if !info.Mode().IsRegular() || info.Size() <= sha256.Size || info.Size() > s.policy.MaxEntry+sha256.Size {
			if err := os.Remove(filepath.Join(s.dir, f.Name())); err != nil && !os.IsNotExist(err) {
				return false
			}
			continue
		}
		used := info.ModTime()
		if prior, ok := s.index[name]; ok {
			used = prior.used
		}
		index[name] = entry{speculative, charge(info.Size()), info.ModTime(), used}
		if speculative {
			unused += charge(info.Size())
		}
		total += charge(info.Size())
	}
	s.index = index
	s.indexed = true
	s.stats.Used = total
	s.stats.Unused = unused
	s.trimUnusedLocked()
	if total > s.policy.Limit {
		s.trimLocked("", 0)
	}
	return true
}

// The file name records unused prefetch state without a second index file.
// Promotion is a rename, never a copy, and retains the original modification time.
func (s *Store) path(key string, unused bool) string {
	if unused {
		key = "p-" + key
	}
	return filepath.Join(s.dir, key)
}
func (s *Store) promoteLocked(key string) {
	e := s.index[key]
	if e.unused && os.Rename(s.path(key, true), s.path(key, false)) == nil {
		e.unused = false
		s.index[key] = e
		s.stats.Unused -= e.size
		s.stats.Promoted++
	}
}
func (s *Store) trimUnusedLocked() {
	if s.stats.Unused <= s.policy.Limit*15/100 {
		return
	}
	var keys []string
	for key, e := range s.index {
		if e.unused {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return s.index[keys[i]].used.Before(s.index[keys[j]].used) })
	for _, key := range keys {
		if s.stats.Unused <= s.policy.Limit*15/100 {
			break
		}
		s.removeLocked(key)
	}
}

func (s *Store) removeLocked(key string) {
	if err := os.Remove(s.path(key, s.index[key].unused)); err != nil && !os.IsNotExist(err) {
		return
	}
	if s.index[key].unused {
		s.stats.Unused -= s.index[key].size
	}
	s.stats.Used -= s.index[key].size
	delete(s.warm, key)
	delete(s.index, key)
	s.stats.Evictions++
}

// Protect the previous generation until the atomic replacement succeeds.
// The old file and all temporary bytes must fit simultaneously.
func (s *Store) trimLocked(keep string, extra int64) {
	if s.stats.Used+extra <= s.policy.Limit*9/10 {
		return
	}
	keys := make([]string, 0, len(s.index))
	for key := range s.index {
		if key != keep {
			keys = append(keys, key)
		}
	}
	now := s.now()
	sort.Slice(keys, func(i, j int) bool {
		a, b := s.index[keys[i]], s.index[keys[j]]
		if a.unused != b.unused {
			return a.unused
		}
		ea, eb := now.Sub(a.saved) >= s.policy.Retain, now.Sub(b.saved) >= s.policy.Retain
		if ea != eb {
			return ea
		}
		return a.used.Before(b.used)
	})
	for _, key := range keys {
		if s.stats.Used+extra <= s.policy.Limit*3/4 {
			break
		}
		s.removeLocked(key)
	}
}

func checksum(key string, data []byte) []byte {
	h := sha256.New()
	h.Write([]byte(key))
	h.Write(data)
	return h.Sum(nil)
}

func (s *Store) readLocked(key string) (data []byte, stale bool) {
	// A reboot followed by cache-only previews must not stat every file.
	if s.dir == "" || s.policy.Limit <= 0 {
		return nil, false
	}
	e, ok := s.index[key]
	if !ok && !s.indexed {
		fi, err := os.Lstat(s.path(key, false))
		unused := os.IsNotExist(err)
		if unused {
			fi, err = os.Lstat(s.path(key, true))
		}
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > s.policy.MaxEntry+sha256.Size || charge(fi.Size()) > s.policy.Limit {
			return nil, false
		}
		if s.index == nil {
			s.index = make(map[string]entry)
		}
		e = entry{unused, charge(fi.Size()), fi.ModTime(), fi.ModTime()}
		if unused {
			s.stats.Unused += e.size
		}
		s.index[key] = e
		s.stats.Used += e.size
		ok = true
	}
	if !ok {
		return nil, false
	}
	now := s.now()
	age := now.Sub(e.saved)
	if age >= 0 && age < s.policy.Retain {
		if warm := s.warm[key]; warm != nil {
			delete(s.warm, key)
			e.used = now
			s.index[key] = e
			s.stats.WarmHits++
			return warm, age >= s.policy.Fresh
		}
		b, err := os.ReadFile(s.path(key, e.unused))
		if err == nil && len(b) > sha256.Size && int64(len(b)) <= s.policy.MaxEntry+sha256.Size &&
			string(b[:sha256.Size]) == string(checksum(key, b[sha256.Size:])) {
			e.used = now
			s.index[key] = e
			return b[sha256.Size:], age >= s.policy.Fresh
		}
	}
	s.removeLocked(key)
	return nil, false
}

func (s *Store) writeLocked(key string, data []byte, speculative bool) {
	if len(data) == 0 || int64(len(data)) > s.policy.MaxEntry || !s.initLocked() {
		return
	}
	size := charge(int64(len(data)) + sha256.Size)
	if size > s.policy.Limit {
		return
	}
	prior := s.index[key]
	unused := speculative && (prior.unused || prior.size == 0)
	if speculative && (s.stats.Used+size > s.policy.Limit*9/10 || (unused && s.stats.Unused+size-prior.size > s.policy.Limit*15/100)) {
		s.stats.Skipped++
		return
	}
	if !speculative {
		s.trimLocked(key, size)
	}
	if prior.unused && !unused {
		s.promoteLocked(key)
		if s.index[key].unused {
			return
		}
	}
	if s.stats.Used+size > s.policy.Limit {
		return
	}
	buf := append(checksum(key, data), data...)
	if err := atomicfile.Write(s.path(key, unused), buf, 0600); err != nil {
		s.stats.WriteErrors++
		return
	}
	s.stats.Used += size - s.index[key].size
	now := s.now()
	if unused {
		s.stats.Unused += size - prior.size
	}
	s.index[key] = entry{unused, size, now, now}
	delete(s.warm, key)
	s.stats.Writes++
	s.stats.WrittenBytes += int64(len(buf))
}

var ErrMiss = errors.New("asset cache miss")

// Fetch returns bytes, whether they are safe to persist, and a transport error.
// A nil fetch is strictly local. Returned slices must never be mutated.
type Fetch func(context.Context) ([]byte, bool, error)

func (s *Store) Get(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	if !valid(key) {
		return nil, ErrMiss
	}
	s.mu.Lock()
	if s.closed || ctx.Err() != nil {
		s.mu.Unlock()
		return nil, context.Canceled
	}
	data, stale := s.readLocked(key)
	if data != nil {
		s.stats.Hits++
		if !IsSpeculative(ctx) {
			s.promoteLocked(key)
		}
	} else {
		s.stats.Misses++
	}
	if stale {
		s.stats.Stale++
	}
	if fetch == nil || (data != nil && !stale) {
		s.mu.Unlock()
		if data == nil {
			return nil, ErrMiss
		}
		return data, nil
	}
	f := s.pending[key]
	if f == nil {
		work, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &flight{unused: IsSpeculative(ctx), done: make(chan struct{}), cancel: cancel}
		s.pending[key] = f
		s.stats.Fetches++
		s.wg.Add(1)
		go s.run(work, key, f, fetch)
	} else {
		if !IsSpeculative(ctx) {
			f.unused = false
		}
		s.stats.Joined++
	}
	// A stale refresh keeps a background reference until completion.
	f.waiters++
	s.mu.Unlock()
	if data != nil {
		return data, nil
	}
	select {
	case <-f.done:
		return f.data, f.err
	case <-ctx.Done():
		s.mu.Lock()
		f.waiters--
		if f.waiters == 0 && s.pending[key] == f {
			delete(s.pending, key)
			f.cancel()
		}
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (s *Store) run(ctx context.Context, key string, f *flight, fetch Fetch) {
	defer s.wg.Done()
	defer f.cancel()
	data, ok, err := fetch(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending[key] == f {
		delete(s.pending, key)
		if err == nil && ok {
			s.writeLocked(key, data, f.unused)
		}
	} else {
		data, err = nil, context.Canceled
	}
	f.data, f.err = data, err
	close(f.done)
}

func (s *Store) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	return s.stats
}

func (s *Store) cancelLocked() {
	s.generation++
	clear(s.warm)
	for key, f := range s.pending {
		delete(s.pending, key)
		f.cancel()
	}
}

func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelLocked()
	if !s.initLocked() {
		return ErrMiss
	}
	for key := range s.index {
		s.removeLocked(key)
	}
	if len(s.index) > 0 {
		return errors.New("asset cache: incomplete removal")
	}
	return nil
}

func (s *Store) Close() {
	s.mu.Lock()
	s.closed = true
	s.cancelLocked()
	s.mu.Unlock()
	s.wg.Wait()
}

// Put publishes already validated, caller-supplied bytes (e.g. a redacted
// snapshot). Never let a previous fetch replace a newer explicit publication.
func (s *Store) Put(key string, data []byte) bool {
	return s.PutContext(context.Background(), key, data)
}

func (s *Store) PutContext(ctx context.Context, key string, data []byte) bool {
	if !valid(key) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if f := s.pending[key]; f != nil {
		delete(s.pending, key)
		f.cancel()
	}
	before := s.stats.Writes
	s.writeLocked(key, data, IsSpeculative(ctx))
	return s.stats.Writes > before
}

// Resize serializes quota changes with writes. Lowering the limit also
// reclaims old files that have not been opened in this process yet.
func (s *Store) Resize(limit int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || limit <= 0 || limit == s.policy.Limit {
		return
	}
	old := s.policy.Limit
	s.policy.Limit, s.stats.Limit = limit, limit
	if limit < old && s.initLocked() {
		s.trimUnusedLocked()
		s.trimLocked("", 0)
	}
}

// Preload follows a short list of opaque local pointers, one at a time.
// No directory scan, callback or fetch is allowed on this path.
func (s *Store) Preload(pointers []string, budget int) {
	s.PreloadGroup(pointers, budget, nil)
}

// PreloadGroup also warms one level of immutable dependencies. The decoder
// must only parse the supplied manifest. It runs outside the store lock.
func (s *Store) PreloadGroup(pointers []string, budget int, dependencies func([]byte) []string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	generation := s.generation
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		warm := func(key string) []byte {
			if budget <= 0 || !valid(key) || s.warm[key] != nil {
				return nil
			}
			data, old := s.readLocked(key)
			if old || len(data) == 0 || len(data) > budget {
				return nil
			}
			if s.warm == nil {
				s.warm = make(map[string][]byte)
			}
			s.warm[key] = data
			budget -= len(data)
			s.stats.Preloaded++
			return data
		}
		for _, pointer := range pointers {
			if !valid(pointer) || budget <= 0 {
				continue
			}
			s.mu.Lock()
			if s.closed || s.generation != generation {
				s.mu.Unlock()
				return
			}
			address, stale := s.readLocked(pointer)
			var raw []byte
			if !stale {
				raw = warm(string(address))
			}
			s.mu.Unlock()
			if len(raw) == 0 || dependencies == nil {
				continue
			}
			for _, child := range dependencies(raw) {
				s.mu.Lock()
				if s.closed || s.generation != generation {
					s.mu.Unlock()
					return
				}
				warm(child)
				s.mu.Unlock()
			}
		}
	}()
}

func (s *Store) DropPreload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	clear(s.warm)
}

// Contains reports whether this process still tracks a previously written key.
// It does not scan the directory on a cold start.
func (s *Store) Contains(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.index[key]
	return ok && !s.closed
}

func (s *Store) Fresh(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.index[key]
	return ok && !s.closed && s.now().Sub(e.saved) < s.policy.Fresh
}

// PutManifest checks dependency residency after making room and before
// replacing a previous snapshot. Later independent eviction is a safe miss.
func (s *Store) PutManifest(key string, data []byte, dependencies []string) bool {
	return s.PutManifestContext(context.Background(), key, data, dependencies)
}

func (s *Store) PutManifestContext(ctx context.Context, key string, data []byte, dependencies []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !valid(key) || len(data) == 0 || int64(len(data)) > s.policy.MaxEntry || !s.initLocked() {
		return false
	}
	if !IsSpeculative(ctx) {
		s.trimLocked(key, charge(int64(len(data))+sha256.Size))
	}
	for _, id := range dependencies {
		if _, ok := s.index[id]; !ok || id == key {
			return false
		}
	}
	before := s.stats.Writes
	s.writeLocked(key, data, IsSpeculative(ctx))
	return s.stats.Writes > before
}

// Limit avoids indexing a cold cache simply to read its budget.
func (s *Store) Limit() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy.Limit
}
