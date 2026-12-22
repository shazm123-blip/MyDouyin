package media

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

const (
	vodCacheChunkSize   int64 = 256 << 10 // 256 KiB fixed chunk index
	vodRouteCacheLimit  int64 = 24 << 20  // 24 MiB per-route LRU budget
	vodGlobalCacheLimit int64 = 64 << 20  // 64 MiB global LRU budget across all routes
	vodCacheMaxReadSpan int64 = 1 << 20   // cap single locked copy span to 1 MiB
	vodCacheHoleScanMax int64 = 64        // scan up to 64 chunks (16 MiB) for next cached chunk
)

var defaultVODCache = newDefaultVODCachePool()

func newDefaultVODCachePool() *vodCachePool {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return newVODCachePool(16<<20, 8<<20, vodCacheChunkSize)
	}
	return newVODCachePool(vodGlobalCacheLimit, vodRouteCacheLimit, vodCacheChunkSize)
}

// TrimCaches evicts all buffered VOD proxy chunks and active MKV, SABR, DASH,
// and FLV segment caches, and drops idle upstream proxy connections to return
// memory promptly under mobile/TV memory pressure.
func TrimCaches() {
	defaultVODCache.clearAll()
	localProxy.trimRouteCaches()
	DropIdleConnections()
}

type cacheTrimmer interface {
	trimCache()
}

func (p *streamProxy) trimRouteCaches() {
	if p == nil {
		return
	}
	p.mu.RLock()
	trimmers := make([]cacheTrimmer, 0, len(p.routes))
	for _, r := range p.routes {
		if r == nil {
			continue
		}
		if r.mkvPlan != nil {
			trimmers = append(trimmers, r.mkvPlan)
		}
		if r.sabr != nil {
			trimmers = append(trimmers, r.sabr)
		}
		if r.dash != nil {
			trimmers = append(trimmers, r.dash)
		}
		if r.flv != nil {
			trimmers = append(trimmers, r.flv)
		}
		if r.split != nil {
			trimmers = append(trimmers, r.split)
		}
	}
	p.mu.RUnlock()
	for _, t := range trimmers {
		t.trimCache()
	}
}

func (p *vodCachePool) clearAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.lruTail != nil {
		p.detachLocked(p.lruTail)
	}
}

type vodCachePool struct {
	mu        sync.Mutex
	globalMax int64
	routeMax  int64
	chunkSize int64
	used      int64
	lruHead   *vodCacheEntry // most recently used
	lruTail   *vodCacheEntry // least recently used
	bufPool   sync.Pool      // pools *[]byte of len == chunkSize
}

type vodRouteCache struct {
	pool    *vodCachePool
	total   int64
	etag    string
	closed  bool
	used    int64
	chunks  map[int64]*vodCacheEntry
	lruHead *vodCacheEntry
	lruTail *vodCacheEntry
	onBytes func(int)
}

type vodCacheEntry struct {
	route        *vodRouteCache
	chunkIdx     int64
	lo, hi       int    // valid byte slice [lo, hi) within buf
	buf          []byte // fixed-size chunkSize buffer pooled by vodCachePool
	gPrev, gNext *vodCacheEntry
	rPrev, rNext *vodCacheEntry
}

func newVODCachePool(globalMax, routeMax, chunkSize int64) *vodCachePool {
	return &vodCachePool{
		globalMax: globalMax,
		routeMax:  routeMax,
		chunkSize: chunkSize,
	}
}

func (p *vodCachePool) getBuf() []byte {
	if bp, ok := p.bufPool.Get().(*[]byte); ok && bp != nil && int64(len(*bp)) == p.chunkSize {
		return *bp
	}
	return make([]byte, p.chunkSize)
}

func (p *vodCachePool) putBuf(buf []byte) {
	if int64(len(buf)) == p.chunkSize {
		b := buf
		p.bufPool.Put(&b)
	}
}

func (p *vodCachePool) newRoute(total int64) *vodRouteCache {
	return &vodRouteCache{
		pool:   p,
		total:  total,
		chunks: make(map[int64]*vodCacheEntry),
	}
}

func (p *vodCachePool) usedBytes() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

func (rc *vodRouteCache) usedBytes() int64 {
	if rc == nil {
		return 0
	}
	rc.pool.mu.Lock()
	defer rc.pool.mu.Unlock()
	return rc.used
}

func (rc *vodRouteCache) totalSize() int64 {
	if rc == nil {
		return 0
	}
	rc.pool.mu.Lock()
	defer rc.pool.mu.Unlock()
	return rc.total
}

// A route must never splice bytes from different representations.
func (rc *vodRouteCache) acceptObject(total int64, etag string) bool {
	rc.pool.mu.Lock()
	defer rc.pool.mu.Unlock()
	if rc.closed {
		return false
	}
	if (rc.total > 0 && total != rc.total) || (rc.etag != "" && etag != "" && rc.etag != etag) {
		rc.closeLocked()
		return false
	}
	rc.total = total
	if etag != "" {
		rc.etag = etag
	}
	return true
}

// Close releases all cached chunks owned by this route immediately.
func (rc *vodRouteCache) Close() {
	if rc == nil {
		return
	}
	p := rc.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	rc.closeLocked()
}

func (rc *vodRouteCache) closeLocked() {
	p := rc.pool
	if rc.closed {
		return
	}
	rc.closed = true
	for e := rc.lruHead; e != nil; {
		next := e.rNext
		p.unlinkGlobalLocked(e)
		e.rPrev, e.rNext = nil, nil
		p.putBuf(e.buf)
		e.buf = nil
		e = next
	}
	p.used -= rc.used
	if p.used < 0 {
		p.used = 0
	}
	rc.used = 0
	rc.chunks = nil
	rc.lruHead, rc.lruTail = nil, nil
}

// put stores raw upstream bytes starting at 0-based file offset into the
// chunked LRU cache, enforcing per-route and global memory caps.
func (rc *vodRouteCache) put(offset int64, data []byte) {
	if rc == nil || offset < 0 || len(data) == 0 {
		return
	}
	p := rc.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if rc.closed || p.routeMax <= 0 || p.globalMax <= 0 {
		return
	}
	pos := offset
	rem := data
	cs := p.chunkSize
	for len(rem) > 0 {
		idx := pos / cs
		lo := int(pos % cs)
		take := min(int(cs)-lo, len(rem))
		hi := lo + take
		slice := rem[:take]

		if e := rc.chunks[idx]; e != nil {
			switch {
			case lo >= e.lo && hi <= e.hi:
				// Already fully covered; keep existing bytes and refresh LRU.
				p.touchLocked(e)
			case lo <= e.hi && hi >= e.lo:
				// Overlapping or adjacent within the chunk: write in place into the
				// fixed-size chunk buffer with zero heap reallocation.
				copy(e.buf[lo:hi], slice)
				e.lo = min(lo, e.lo)
				e.hi = max(hi, e.hi)
				p.touchLocked(e)
			default:
				// Disjoint range inside the same chunk: reuse the buffer in place.
				copy(e.buf[lo:hi], slice)
				e.lo, e.hi = lo, hi
				p.touchLocked(e)
			}
		} else {
			buf := p.getBuf()
			copy(buf[lo:hi], slice)
			e := &vodCacheEntry{
				route:    rc,
				chunkIdx: idx,
				lo:       lo,
				hi:       hi,
				buf:      buf,
			}
			rc.chunks[idx] = e
			p.pushFrontLocked(e)
			rc.used += cs
			p.used += cs
		}

		for rc.used > p.routeMax && rc.lruTail != nil {
			p.evictLocked(rc.lruTail)
		}
		for p.used > p.globalMax && p.lruTail != nil {
			p.evictLocked(p.lruTail)
		}

		pos += int64(take)
		rem = rem[take:]
	}
}

// hasAt reports whether offset is currently cached.
func (rc *vodRouteCache) hasAt(offset int64) bool {
	return rc.covers(offset, offset+1)
}

// covers checks the entire buffered span [offset, end), without copying it.
func (rc *vodRouteCache) covers(offset, end int64) bool {
	if rc == nil || offset < 0 || offset >= end {
		return false
	}
	p := rc.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if rc.closed {
		return false
	}
	for offset < end {
		e := rc.chunks[offset/p.chunkSize]
		rel := int(offset % p.chunkSize)
		if e == nil || rel < e.lo || rel >= e.hi {
			return false
		}
		offset += int64(e.hi - rel)
	}
	return true
}

// readPrefix copies only the contiguous hit into caller-owned storage. Never
// hand a pooled chunk to a writer after unlocking: trim may already reuse it.
func (rc *vodRouteCache) readPrefix(offset int64, dst []byte) []byte {
	if rc == nil || offset < 0 || len(dst) == 0 {
		return nil
	}
	p := rc.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	limit := min(len(dst), int(vodCacheMaxReadSpan))
	n := 0
	for n < limit {
		e := rc.chunks[offset/p.chunkSize]
		rel := int(offset % p.chunkSize)
		if e == nil || rel < e.lo || rel >= e.hi {
			break
		}
		p.touchLocked(e)
		copied := copy(dst[n:limit], e.buf[rel:e.hi])
		n += copied
		offset += int64(copied)
	}
	return dst[:n]
}

// nextHoleEnd returns the inclusive end offset of the uncached hole starting
// at pos (clamped to end). If a later cached chunk begins within end, the hole
// stops just before that cached chunk so the caller does not re-fetch it.
func (rc *vodRouteCache) nextHoleEnd(pos, end int64) int64 {
	if rc == nil || pos > end {
		return end
	}
	p := rc.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if rc.closed {
		return end
	}
	cs := p.chunkSize
	startIdx := pos / cs
	endIdx := min(end/cs, startIdx+vodCacheHoleScanMax)
	for idx := startIdx; idx <= endIdx; idx++ {
		e := rc.chunks[idx]
		if e == nil {
			continue
		}
		entryStart := idx*cs + int64(e.lo)
		if entryStart > pos && entryStart <= end {
			return entryStart - 1
		}
	}
	return end
}

func (p *vodCachePool) pushFrontLocked(e *vodCacheEntry) {
	// Global LRU head
	e.gPrev = nil
	e.gNext = p.lruHead
	if p.lruHead != nil {
		p.lruHead.gPrev = e
	} else {
		p.lruTail = e
	}
	p.lruHead = e

	// Route LRU head
	rc := e.route
	e.rPrev = nil
	e.rNext = rc.lruHead
	if rc.lruHead != nil {
		rc.lruHead.rPrev = e
	} else {
		rc.lruTail = e
	}
	rc.lruHead = e
}

func (p *vodCachePool) unlinkGlobalLocked(e *vodCacheEntry) {
	if e.gPrev != nil {
		e.gPrev.gNext = e.gNext
	} else if p.lruHead == e {
		p.lruHead = e.gNext
	}
	if e.gNext != nil {
		e.gNext.gPrev = e.gPrev
	} else if p.lruTail == e {
		p.lruTail = e.gPrev
	}
	e.gPrev, e.gNext = nil, nil
}

func (p *vodCachePool) unlinkRouteLocked(e *vodCacheEntry) {
	rc := e.route
	if e.rPrev != nil {
		e.rPrev.rNext = e.rNext
	} else if rc.lruHead == e {
		rc.lruHead = e.rNext
	}
	if e.rNext != nil {
		e.rNext.rPrev = e.rPrev
	} else if rc.lruTail == e {
		rc.lruTail = e.rPrev
	}
	e.rPrev, e.rNext = nil, nil
}

func (p *vodCachePool) touchLocked(e *vodCacheEntry) {
	if p.lruHead != e {
		p.unlinkGlobalLocked(e)
		e.gNext = p.lruHead
		if p.lruHead != nil {
			p.lruHead.gPrev = e
		} else {
			p.lruTail = e
		}
		p.lruHead = e
	}
	rc := e.route
	if rc.lruHead != e {
		p.unlinkRouteLocked(e)
		e.rNext = rc.lruHead
		if rc.lruHead != nil {
			rc.lruHead.rPrev = e
		} else {
			rc.lruTail = e
		}
		rc.lruHead = e
	}
}

func (p *vodCachePool) evictLocked(e *vodCacheEntry) {
	p.putBuf(p.detachLocked(e))
}

// Under memory pressure drop the backing array instead of keeping it warm.
func (p *vodCachePool) detachLocked(e *vodCacheEntry) []byte {
	if e == nil {
		return nil
	}
	rc := e.route
	delete(rc.chunks, e.chunkIdx)
	p.unlinkGlobalLocked(e)
	p.unlinkRouteLocked(e)
	n := int64(len(e.buf))
	rc.used -= n
	p.used -= n
	if rc.used < 0 {
		rc.used = 0
	}
	if p.used < 0 {
		p.used = 0
	}
	buf := e.buf
	e.buf = nil
	return buf
}

// wrapClientWithVODCache returns a shallow copy of base whose Transport caches
// raw upstream Range responses in cache so encrypted (CENC AES-CTR) routes can
// serve backward seeks from memory before applying offset-exact decryption.
func wrapClientWithVODCache(base *http.Client, cache *vodRouteCache) *http.Client {
	if base == nil || cache == nil {
		return base
	}
	rt := base.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	cp := *base
	cp.Transport = &vodCacheTransport{
		base:   rt,
		client: base,
		cache:  cache,
	}
	return &cp
}

type vodCacheTransport struct {
	base   http.RoundTripper
	client *http.Client
	cache  *vodRouteCache
}

func (t *vodCacheTransport) CloseIdleConnections() {
	if ci, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		ci.CloseIdleConnections()
	}
}

func (t *vodCacheTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet ||
		req.Header.Get("If-Range") != "" ||
		req.Header.Get("If-None-Match") != "" ||
		req.Header.Get("If-Modified-Since") != "" {
		return t.base.RoundTrip(req)
	}
	rg := req.Header.Get("Range")
	if total := t.cache.totalSize(); total > 0 && rg != "" {
		if start, end, partial, ok := parseSingleByteRange(rg, total); ok && partial && t.cache.hasAt(start) {
			h := make(http.Header)
			h.Set("Content-Type", "application/octet-stream")
			h.Set("Accept-Ranges", "bytes")
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
			h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			return &http.Response{
				StatusCode:    http.StatusPartialContent,
				Status:        fmt.Sprintf("%d %s", http.StatusPartialContent, http.StatusText(http.StatusPartialContent)),
				Proto:         "HTTP/1.1",
				ProtoMajor:    1,
				ProtoMinor:    1,
				Header:        h,
				ContentLength: end - start + 1,
				Request:       req,
				Body: &vodHybridReader{
					ctx:    req.Context(),
					req:    req,
					client: t.client,
					cache:  t.cache,
					pos:    start,
					end:    end,
				},
			}, nil
		}
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	// Unknown-length full responses cannot seed a range cache.
	if resp.StatusCode == http.StatusOK && resp.ContentLength <= 0 {
		return resp, nil
	}
	start, end, err := t.cache.validateResponse(resp, rg)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	resp.Body = &vodTeeReadCloser{rc: resp.Body, cache: t.cache, offset: start, end: end}
	return resp, nil
}

// Validate before exposing any bytes, both on a cold fetch and when filling a hole.
// Some upstreams cap the returned range. Resume from its actual end in that case.
func (rc *vodRouteCache) validateResponse(resp *http.Response, requested string) (int64, int64, error) {
	bad := func() (int64, int64, error) {
		return 0, 0, fmt.Errorf("media: inconsistent upstream range for %s", requested)
	}
	if enc := resp.Header.Get("Content-Encoding"); resp.Uncompressed || (enc != "" && !strings.EqualFold(enc, "identity")) {
		return bad()
	}
	total := resp.ContentLength
	start, end := int64(0), total-1
	if resp.StatusCode == http.StatusPartialContent {
		var ok bool
		start, end, total, ok = PartialRange(resp)
		if !ok {
			return bad()
		}
		from, to, partial, valid := parseSingleByteRange(requested, total)
		if !valid || !partial || start != from || end > to {
			return bad()
		}
	} else if total <= 0 || resp.Header.Get("Content-Range") != "" {
		return bad()
	}
	if !rc.acceptObject(total, resp.Header.Get("ETag")) {
		return bad()
	}
	return start, end, nil
}

// canSkipRange permits a small bounded skip only on an unencoded whole
// response for the same resource. Never drain an ignored distant seek.
func canSkipRange(resp *http.Response, pos, total int64) bool {
	enc := resp.Header.Values("Content-Encoding")
	return pos >= 0 && pos <= vodCacheMaxReadSpan && !resp.Uncompressed && len(resp.Header.Values("Content-Range")) == 0 &&
		(len(enc) == 0 || len(enc) == 1 && strings.EqualFold(enc[0], "identity")) &&
		(resp.ContentLength < 0 || resp.ContentLength == total)
}

// PartialRange returns the inclusive range and resource size of a consistent
// identity 206. Callers must also match the requested offsets and count reads.
func PartialRange(resp *http.Response) (start, end, total int64, ok bool) {
	if resp.StatusCode != http.StatusPartialContent || resp.Uncompressed || len(resp.Header.Values("Content-Range")) != 1 {
		return
	}
	if enc := resp.Header.Values("Content-Encoding"); len(enc) > 1 || len(enc) == 1 && !strings.EqualFold(enc[0], "identity") {
		return
	}
	start, end, total, ok = parseContentRange(resp.Header.Get("Content-Range"))
	return start, end, total, ok && (resp.ContentLength < 0 || resp.ContentLength == end-start+1)
}

func parseContentRange(cr string) (start, end, total int64, ok bool) {
	unit, spec, _ := strings.Cut(strings.TrimSpace(cr), " ")
	span, size, _ := strings.Cut(spec, "/")
	lo, hi, _ := strings.Cut(span, "-")
	start, e1 := strconv.ParseInt(lo, 10, 64)
	end, e2 := strconv.ParseInt(hi, 10, 64)
	total, e3 := strconv.ParseInt(size, 10, 64)
	if !strings.EqualFold(unit, "bytes") || strings.Contains(spec, "+") || e1 != nil || e2 != nil || e3 != nil || start < 0 || end < start || end >= total {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

type vodTeeReadCloser struct {
	rc     io.ReadCloser
	cache  *vodRouteCache
	offset int64
	end    int64
}

func (r *vodTeeReadCloser) Read(p []byte) (int, error) {
	if r.offset > r.end {
		return 0, io.EOF
	}
	n, err := r.rc.Read(p[:min(int64(len(p)), r.end-r.offset+1)])
	if n > 0 {
		if r.cache.onBytes != nil {
			r.cache.onBytes(n)
		}
		r.cache.put(r.offset, p[:n])
		r.offset += int64(n)
	}
	if err == io.EOF && r.offset <= r.end {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (r *vodTeeReadCloser) Close() error {
	return r.rc.Close()
}

// vodHybridReader serves [pos, end] by pulling cached prefixes directly from
// memory and fetching only uncached holes from upstream.
type vodHybridReader struct {
	ctx    context.Context
	req    *http.Request
	client *http.Client
	cache  *vodRouteCache
	pos    int64
	end    int64
	upBody io.ReadCloser
	upEnd  int64
	closed bool
}

func (r *vodHybridReader) Read(p []byte) (int, error) {
	if r.closed || r.pos > r.end {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.upBody != nil {
		if r.pos > r.upEnd {
			_ = r.upBody.Close()
			r.upBody = nil
		} else {
			maxRead := min(int64(len(p)), r.upEnd-r.pos+1)
			n, err := r.upBody.Read(p[:maxRead])
			if n > 0 {
				if r.cache.onBytes != nil {
					r.cache.onBytes(n)
				}
				r.cache.put(r.pos, p[:n])
				r.pos += int64(n)
				if r.pos > r.upEnd {
					_ = r.upBody.Close()
					r.upBody = nil
				}
				return n, nil
			}
			_ = r.upBody.Close()
			r.upBody = nil
			if err != nil && err != io.EOF {
				return 0, err
			}
			if r.pos <= r.upEnd {
				return 0, io.ErrUnexpectedEOF
			}
			if r.pos > r.end {
				return 0, io.EOF
			}
		}
	}
	dst := p[:min(int64(len(p)), r.end-r.pos+1)]
	if n := len(r.cache.readPrefix(r.pos, dst)); n > 0 {
		r.pos += int64(n)
		return n, nil
	}
	holeEnd := r.cache.nextHoleEnd(r.pos, r.end)
	upReq := r.req.Clone(r.ctx)
	upReq.Header = r.req.Header.Clone()
	upReq.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", r.pos, holeEnd))
	resp, err := fetch(r.client, upReq)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return 0, fmt.Errorf("media: upstream HTTP %d", resp.StatusCode)
	}
	_, actualEnd, err := r.cache.validateResponse(resp, upReq.Header.Get("Range"))
	if err != nil {
		resp.Body.Close()
		return 0, err
	}
	if resp.StatusCode == http.StatusOK && r.pos > 0 {
		// Bound the bandwidth cost of servers that ignore Range on a distant seek.
		if !canSkipRange(resp, r.pos, r.cache.totalSize()) {
			resp.Body.Close()
			return 0, fmt.Errorf("media: upstream ignored range at %d", r.pos)
		}
		if _, err := io.CopyN(io.Discard, resp.Body, r.pos); err != nil {
			resp.Body.Close()
			return 0, err
		}
	}
	r.upBody = resp.Body
	r.upEnd = min(holeEnd, actualEnd)
	return r.Read(p)
}

func (r *vodHybridReader) Close() error {
	r.closed = true
	if r.upBody != nil {
		err := r.upBody.Close()
		r.upBody = nil
		return err
	}
	return nil
}
