package core

// Only successful, nonempty foreground first pages reach this counter.
// A joined request saved an adapter call but still waited for another load.
type catalogOrigin uint8

const (
	catalogUpstream catalogOrigin = iota
	catalogMemory
	catalogFreshDisk
	catalogStale
	catalogPartial
	catalogJoined
)

type catalogResponses struct {
	Upstream, Memory, FreshDisk, Stale, Partial, Joined int64
}

func (s *catalogCache) recordResponse(origin catalogOrigin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &s.stats.Responses
	switch origin {
	case catalogUpstream:
		r.Upstream++
	case catalogMemory:
		r.Memory++
	case catalogFreshDisk:
		r.FreshDisk++
	case catalogStale:
		r.Stale++
	case catalogPartial:
		r.Partial++
	case catalogJoined:
		r.Joined++
	}
}
