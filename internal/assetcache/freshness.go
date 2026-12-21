package assetcache

import (
	"crypto/sha256"
	"os"
)

// FreshFile is for receipt-only requests. A fresh index entry can outlive
// the file after the OS reclaims cache space. Avoid reading the payload or
// changing recency here. A real read still checks the complete checksum.
func (s *Store) FreshFile(key string) bool {
	digest, ok := parseKey(key)
	if !ok {
		return false
	}
	s.files.RLock()
	defer s.files.RUnlock()
	s.ensureSnapshotIndex()
	bucket := &s.bucketMu[digest[0]]
	bucket.RLock()
	defer bucket.RUnlock()
	s.mu.Lock()
	n := s.index[digest]
	if !s.validLocked(n, min(s.policy.Fresh, s.policy.Retain)) {
		s.mu.Unlock()
		return false
	}
	unused, flat, size, last := n.unused, n.flat, n.size, n.lastBlock
	s.mu.Unlock()
	info, err := os.Lstat(s.pathFor(key, digest, unused, flat))
	return err == nil && info.Mode().IsRegular() && info.Size() > sha256.Size &&
		info.Size() <= s.policy.MaxEntry+sha256.Size && charge(info.Size()) == size &&
		(last == 0 || lastBlockBytes(info.Size()) == last)
}

// FreshnessCheck captures a small group of already published files. The
// returned check is only a shortcut for redundant publishers. Readers must
// still verify payloads. Metadata checks catch OS purges outside this store
// without reading files, changing recency or inflating cache hits.
func (s *Store) FreshnessCheck(keys []string) func() bool {
	type file struct {
		digest [32]byte
		seq    uint64
		path   string
		info   os.FileInfo
	}
	files := make([]file, len(keys))
	ttl := min(s.policy.Fresh, s.policy.Retain)
	for i, key := range keys {
		digest, ok := parseKey(key)
		if !ok {
			return nil
		}
		s.mu.Lock()
		n := s.index[digest]
		if !s.validLocked(n, ttl) || n.busy {
			s.mu.Unlock()
			return nil
		}
		f := file{digest: digest, seq: n.seq, path: s.nodePath(n)}
		s.mu.Unlock()
		info, err := os.Lstat(f.path)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		f.info = info
		files[i] = f
	}
	return func() bool {
		for _, f := range files {
			info, err := os.Lstat(f.path)
			if err != nil || !os.SameFile(info, f.info) || info.Size() != f.info.Size() || !info.ModTime().Equal(f.info.ModTime()) {
				return false
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, f := range files {
			n := s.index[f.digest]
			if !s.validLocked(n, ttl) || n.busy || n.seq != f.seq {
				return false
			}
		}
		return true
	}
}
