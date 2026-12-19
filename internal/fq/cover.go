package fq

import (
	"context"
	"time"
)

type coverBatch struct {
	ids    []string
	covers map[string]string
	done   chan struct{}
}

// BatchBookCover combines concurrent visible misses only. The first caller owns the bounded
// request. If it leaves, remaining callers can still use their own web fallback.
func (s *Service) BatchBookCover(ctx context.Context, id string) string {
	if !s.appScoreEnrich || !isCommentNumericID(id) || ctx.Err() != nil {
		return ""
	}
	s.coverMu.Lock()
	batch := s.coverBatch
	leader := batch == nil
	if leader {
		batch = &coverBatch{done: make(chan struct{}), covers: make(map[string]string)}
		s.coverBatch = batch
	}
	batch.ids = append(batch.ids, id)
	s.coverMu.Unlock()
	if !leader {
		select {
		case <-ctx.Done():
			return ""
		case <-batch.done:
			return batch.covers[id]
		}
	}
	defer close(batch.done)
	select {
	case <-time.After(20 * time.Millisecond):
	case <-ctx.Done():
	}
	s.coverMu.Lock()
	s.coverBatch = nil
	s.coverMu.Unlock()
	if len(batch.ids) > 1 && ctx.Err() == nil {
		short, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		_, _ = s.app.fetchBookMetadata(short, batch.ids, batch.covers)
	}
	return batch.covers[id]
}

// BookDetailCover bypasses the cached detail without fetching scores or
// recording progress. Use only when the batch result is absent or unusable.
func (s *Service) BookDetailCover(ctx context.Context, id, old string) string {
	if ctx.Err() != nil {
		return ""
	}
	if d, err := s.web.BookDetail(ctx, id); err == nil && d != nil && d.BookID == id && d.CoverURL != "" && d.CoverURL != old {
		return sanitizeCloudCoverURL(d.CoverURL)
	}
	if s.app != nil && ctx.Err() == nil {
		if d, err := s.app.BookDetail(ctx, id); err == nil && d != nil && d.BookID == id {
			return sanitizeCloudCoverURL(d.CoverURL)
		}
	}
	return ""
}

// Update only the matching entry. A concurrent sync, progress update or
// removal must not be undone by a late image response.
func (s *Service) RememberBookCover(id, old, fresh string) {
	fresh = sanitizeCloudCoverURL(fresh)
	if fresh == "" || fresh == old {
		return
	}
	store := s.store
	key := shelfBookKey(BuiltinSourceID, id)
	store.mu.Lock()
	defer store.mu.Unlock()
	it, ok := store.items[key]
	if !ok || it.CoverURL != old {
		return
	}
	next := it
	next.CoverURL = fresh
	store.items[key] = next
	if err := store.saveLocked(); err != nil {
		store.items[key] = it
	}
}
