package media

import (
	"bytes"
	"context"
	"crypto/aes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestVODProxyCacheRewindHitsMemoryAndReleasesOnClose(t *testing.T) {
	// Deterministic 1.2 MiB payload so every byte offset is unique.
	payload := make([]byte, 1200<<10)
	for i := range payload {
		payload[i] = byte((i*31 + i/257) & 0xff)
	}

	var upstreamHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		http.ServeContent(w, r, "clip.mp4", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	pu, release, err := localProxy.register(context.Background(), srv.URL+"/clip.mp4", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	route := localProxy.routeOf(pu)
	if route == nil || route.vodCache == nil {
		release()
		t.Fatal("expected VOD route to attach vodCache")
	}

	// Sequential playback reads [0, 800 KiB), populating chunks beyond headData.
	code, got := httpGetRange(t, pu, fmt.Sprintf("0-%d", (800<<10)-1))
	if code != http.StatusPartialContent || !bytes.Equal(got, payload[:800<<10]) {
		release()
		t.Fatalf("initial range: status=%d len=%d", code, len(got))
	}
	hitsAfterPlay := upstreamHits.Load()

	// Rewind to an unaligned mid-range [300 KiB, 700 KiB): 100% cache hit, zero new upstream requests.
	start, end := 300<<10+17, 700<<10-13
	code, rewind := httpGetRange(t, pu, fmt.Sprintf("%d-%d", start, end))
	if code != http.StatusPartialContent || !bytes.Equal(rewind, payload[start:end+1]) {
		release()
		t.Fatalf("rewind range mismatch: status=%d len=%d want=%d", code, len(rewind), end-start+1)
	}
	if upstreamHits.Load() != hitsAfterPlay {
		release()
		t.Fatalf("rewind hit upstream: hits=%d want=%d", upstreamHits.Load(), hitsAfterPlay)
	}

	// Overlapping range [600 KiB, 1000 KiB): cached prefix stitches seamlessly with uncached tail.
	s2, e2 := 600<<10, 1000<<10-1
	code, stitched := httpGetRange(t, pu, fmt.Sprintf("%d-%d", s2, e2))
	if code != http.StatusPartialContent || !bytes.Equal(stitched, payload[s2:e2+1]) {
		release()
		t.Fatalf("stitched range mismatch: status=%d len=%d want=%d", code, len(stitched), e2-s2+1)
	}
	hitsAfterStitch := upstreamHits.Load()
	// Re-reading the newly stitched tail must now hit memory too.
	code, tailRewind := httpGetRange(t, pu, fmt.Sprintf("%d-%d", 850<<10, 950<<10-1))
	if code != http.StatusPartialContent || !bytes.Equal(tailRewind, payload[850<<10:950<<10]) {
		release()
		t.Fatalf("tail rewind mismatch: status=%d len=%d", code, len(tailRewind))
	}
	if upstreamHits.Load() != hitsAfterStitch {
		release()
		t.Fatalf("tail rewind hit upstream: hits=%d want=%d", upstreamHits.Load(), hitsAfterStitch)
	}

	if route.vodCache.usedBytes() == 0 {
		release()
		t.Fatal("expected non-zero route cache usage before release")
	}
	release()
	if route.vodCache.usedBytes() != 0 {
		t.Fatalf("route cache not released: used=%d", route.vodCache.usedBytes())
	}
}

// A hole filled from upstream up to a cached island ends with the body's EOF;
// the response must go on into the island, not stop short of its length.
// AVPlayer took the short body for a lost connection on every load of a
// 29-minute 4K Douyin video (#522).
func TestVODProxyCacheFillsHoleUpToCachedIsland(t *testing.T) {
	payload := make([]byte, 1200<<10)
	for i := range payload {
		payload[i] = byte((i*31 + i/257) & 0xff)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "clip.mp4", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	pu, release, err := localProxy.register(context.Background(), srv.URL+"/clip.mp4", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	// The player's first read takes the preflight's connection (headRest).
	if code, got := httpGetRange(t, pu, fmt.Sprintf("0-%d", 300<<10-1)); code != http.StatusPartialContent || !bytes.Equal(got, payload[:300<<10]) {
		t.Fatalf("first range: status=%d len=%d", code, len(got))
	}
	island, islandEnd := 900<<10, 950<<10-1
	if code, got := httpGetRange(t, pu, fmt.Sprintf("%d-%d", island, islandEnd)); code != http.StatusPartialContent || !bytes.Equal(got, payload[island:islandEnd+1]) {
		t.Fatalf("island range: status=%d len=%d", code, len(got))
	}
	start, end := 3789, 1100<<10-1
	code, got := httpGetRange(t, pu, fmt.Sprintf("%d-%d", start, end))
	if code != http.StatusPartialContent || !bytes.Equal(got, payload[start:end+1]) {
		t.Fatalf("range across the island: status=%d len=%d want=%d", code, len(got), end-start+1)
	}
}

func TestVODProxyCacheCENCDecryptRewindHitsMemory(t *testing.T) {
	// Build a progressive CENC MP4 larger than cencProbeSize (64 KiB) so mdat
	// playback fetches from upstream and rewinds verify raw-ciphertext caching
	// followed by offset-exact AES-128-CTR decryption.
	key := []byte("0123456789abcdef")
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}

	ftyp := makeBox("ftyp", []byte("isom\x00\x00\x02\x00isom"))
	const (
		nSamples   = 96
		sampleSize = 4096 // 384 KiB of encrypted samples (> cencProbeSize)
	)
	var clearMdat, encMdat bytes.Buffer
	entries := make([]sencEntry, nSamples)
	for i := range nSamples {
		plain := make([]byte, sampleSize)
		for j := range plain {
			plain[j] = byte((i*13 + j*7 + 5) & 0xff)
		}
		var e sencEntry
		binary.BigEndian.PutUint64(e.iv[:8], uint64(0x1000+i))
		entries[i] = e
		clearMdat.Write(plain)
		enc := append([]byte(nil), plain...)
		encryptSampleInPlace(block, enc, e)
		encMdat.Write(enc)
	}

	mdatOffset := uint32(len(ftyp) + 8)
	sinf := makeSinfBox("mp4a", "cenc", 8, nil)
	senc := makeSencBox(entries, 8, false)
	toFreeBox := func(b []byte) []byte {
		out := make([]byte, len(b))
		binary.BigEndian.PutUint32(out[0:4], uint32(len(b)))
		copy(out[4:8], "free")
		return out
	}
	makeAudEntry := func(typ string, child []byte) []byte {
		entry := make([]byte, 28) // AudioSampleEntry header
		binary.BigEndian.PutUint16(entry[6:8], 1)
		return makeBox(typ, append(entry, child...))
	}
	makeStszBox := func(count, sz int) []byte {
		body := make([]byte, 8)
		binary.BigEndian.PutUint32(body[0:4], uint32(sz))
		binary.BigEndian.PutUint32(body[4:8], uint32(count))
		return makeFullBox("stsz", 0, 0, body)
	}
	makeStscBox := func(count int) []byte {
		body := make([]byte, 16)
		binary.BigEndian.PutUint32(body[0:4], 1)
		binary.BigEndian.PutUint32(body[4:8], 1)
		binary.BigEndian.PutUint32(body[8:12], uint32(count))
		binary.BigEndian.PutUint32(body[12:16], 1)
		return makeFullBox("stsc", 0, 0, body)
	}
	makeStcoBox := func(off uint32) []byte {
		body := make([]byte, 8)
		binary.BigEndian.PutUint32(body[0:4], 1)
		binary.BigEndian.PutUint32(body[4:8], off)
		return makeFullBox("stco", 0, 0, body)
	}
	makeTrakBox := func(entry, sencBox []byte) []byte {
		tkhd := makeFullBox("tkhd", 0, 3, make([]byte, 80))
		binary.BigEndian.PutUint32(tkhd[12+12:12+16], 1) // track_ID = 1
		var stsdBody bytes.Buffer
		var one [4]byte
		binary.BigEndian.PutUint32(one[:], 1)
		stsdBody.Write(one[:])
		stsdBody.Write(entry)
		stsd := makeFullBox("stsd", 0, 0, stsdBody.Bytes())
		var stbl bytes.Buffer
		stbl.Write(stsd)
		stbl.Write(makeStszBox(nSamples, sampleSize))
		stbl.Write(makeStscBox(nSamples))
		stbl.Write(makeStcoBox(mdatOffset))
		stbl.Write(sencBox)
		return makeBox("trak", append(tkhd, makeBox("mdia", makeBox("minf", makeBox("stbl", stbl.Bytes())))...))
	}
	buildMoov := func(clear bool) []byte {
		if clear {
			return makeBox("moov", makeTrakBox(makeAudEntry("mp4a", toFreeBox(sinf)), toFreeBox(senc)))
		}
		return makeBox("moov", makeTrakBox(makeAudEntry("enca", sinf), senc))
	}

	var encMP4, wantMP4 bytes.Buffer
	encMP4.Write(ftyp)
	encMP4.Write(makeBox("mdat", encMdat.Bytes()))
	encMP4.Write(buildMoov(false))

	wantMP4.Write(ftyp)
	wantMP4.Write(makeBox("mdat", clearMdat.Bytes()))
	wantMP4.Write(buildMoov(true))

	var upstreamHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		http.ServeContent(w, r, "enc.mp4", time.Unix(1700000000, 0), bytes.NewReader(encMP4.Bytes()))
	}))
	defer srv.Close()

	pu, release, err := localProxy.registerOptions(context.Background(), srv.URL+"/enc.mp4", StreamOptions{DecryptKey: key}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	// Read a mid-file encrypted span well past cencProbeSize (64 KiB).
	s1, e1 := 100<<10, 340<<10-1
	code, dec1 := httpGetRange(t, pu, fmt.Sprintf("%d-%d", s1, e1))
	if code != http.StatusPartialContent || !bytes.Equal(dec1, wantMP4.Bytes()[s1:e1+1]) {
		t.Fatalf("first decrypted range mismatch: status=%d len=%d", code, len(dec1))
	}
	hitsAfterFirst := upstreamHits.Load()

	// Rewind to an unaligned sub-range inside the cached ciphertext span:
	// zero upstream hits and byte-identical decrypted plaintext.
	s2, e2 := 140<<10+19, 280<<10-7
	code, dec2 := httpGetRange(t, pu, fmt.Sprintf("%d-%d", s2, e2))
	if code != http.StatusPartialContent || !bytes.Equal(dec2, wantMP4.Bytes()[s2:e2+1]) {
		t.Fatalf("rewind decrypted range mismatch: status=%d len=%d", code, len(dec2))
	}
	if upstreamHits.Load() != hitsAfterFirst {
		t.Fatalf("CENC rewind hit upstream: hits=%d want=%d", upstreamHits.Load(), hitsAfterFirst)
	}
}

func TestVODCachePoolLRUEvictionPerRouteAndGlobal(t *testing.T) {
	t.Parallel()
	const chunk = 64 << 10
	pool := newVODCachePool(5*chunk, 3*chunk, chunk) // global 320 KiB, per-route 192 KiB

	r1 := pool.newRoute(10 * chunk)
	r2 := pool.newRoute(10 * chunk)
	fillChunk := func(tag byte) []byte { return bytes.Repeat([]byte{tag}, chunk) }

	// Fill r1 beyond its 3-chunk cap: chunk 0 must be evicted by LRU.
	for i := int64(0); i < 4; i++ {
		r1.put(i*chunk, fillChunk(byte('A'+i)))
	}
	if r1.usedBytes() != 3*chunk {
		t.Fatalf("r1 used = %d, want %d", r1.usedBytes(), 3*chunk)
	}
	if r1.hasAt(0) {
		t.Fatal("oldest chunk 0 should have been evicted")
	}
	// Touch chunk 1 so chunk 2 becomes LRU in r1.
	if got := r1.readPrefix(1*chunk, make([]byte, 16)); !bytes.Equal(got, bytes.Repeat([]byte{'B'}, 16)) {
		t.Fatalf("chunk 1 read = %q", got)
	}
	r1.put(4*chunk, fillChunk('E'))
	if !r1.hasAt(1*chunk) || r1.hasAt(2*chunk) {
		t.Fatalf("LRU order wrong: has(1)=%v has(2)=%v", r1.hasAt(1*chunk), r1.hasAt(2*chunk))
	}

	// Fill r2 with 3 chunks: global cap (5 chunks) must evict oldest global chunk from r1.
	for i := int64(0); i < 3; i++ {
		r2.put(i*chunk, fillChunk(byte('a'+i)))
	}
	if pool.usedBytes() != 5*chunk {
		t.Fatalf("global used = %d, want %d", pool.usedBytes(), 5*chunk)
	}
	if r1.usedBytes() != 2*chunk || r2.usedBytes() != 3*chunk {
		t.Fatalf("route budgets: r1=%d r2=%d", r1.usedBytes(), r2.usedBytes())
	}

	// Closing routes frees all memory immediately.
	r1.Close()
	if pool.usedBytes() != 3*chunk || r1.usedBytes() != 0 {
		t.Fatalf("after r1.Close: global=%d r1=%d", pool.usedBytes(), r1.usedBytes())
	}
	r2.Close()
	if pool.usedBytes() != 0 || r2.usedBytes() != 0 {
		t.Fatalf("after r2.Close: global=%d r2=%d", pool.usedBytes(), r2.usedBytes())
	}
}

func TestFetchRetriesTransientErrorsAnd5xxAndRespectsCancel(t *testing.T) {
	oldDelay := proxyRetryDelay
	proxyRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { proxyRetryDelay = oldDelay })

	// 1. Two 503s followed by 200 succeeds on the 3rd attempt.
	var statusAttempts atomic.Int32
	srv5xx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := statusAttempts.Add(1); n <= 2 {
			http.Error(w, "temporary", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "recovered")
	}))
	defer srv5xx.Close()

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv5xx.URL+"/v.mp4", nil)
	resp, err := fetch(srv5xx.Client(), req)
	if err != nil {
		t.Fatalf("5xx retry failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "recovered" || statusAttempts.Load() != 3 {
		t.Fatalf("5xx retry: status=%d body=%q attempts=%d", resp.StatusCode, string(body), statusAttempts.Load())
	}

	// 2. Transient network error on first two attempts succeeds on 3rd attempt.
	var netAttempts atomic.Int32
	flakyClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if netAttempts.Add(1) <= 2 {
				return nil, errors.New("connection reset by peer")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Length": []string{"2"}},
				Body:       io.NopCloser(bytes.NewReader([]byte("ok"))),
				Request:    r,
			}, nil
		}),
	}
	req2, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://example.invalid/v.mp4", nil)
	resp2, err := fetch(flakyClient, req2)
	if err != nil {
		t.Fatalf("network retry failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if string(body2) != "ok" || netAttempts.Load() != 3 {
		t.Fatalf("network retry: body=%q attempts=%d", string(body2), netAttempts.Load())
	}

	// 3. Canceled context aborts retry immediately without waiting for proxyRetryDelay.
	proxyRetryDelay = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	var cancelAttempts atomic.Int32
	cancelClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			cancelAttempts.Add(1)
			cancel()
			return nil, errors.New("transient error")
		}),
	}
	start := time.Now()
	req3, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.invalid/v.mp4", nil)
	if _, err := fetch(cancelClient, req3); err == nil {
		t.Fatal("expected error on canceled retry")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond || cancelAttempts.Load() != 1 {
		t.Fatalf("canceled retry took %v with %d attempts", elapsed, cancelAttempts.Load())
	}
}

func TestProxyPoolLimitsAndPrewarmConnection(t *testing.T) {
	t.Parallel()
	tr, ok := localProxy.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", localProxy.client.Transport)
	}
	if tr.MaxConnsPerHost != 32 || tr.MaxIdleConnsPerHost != 32 {
		t.Fatalf("pool limits: MaxConnsPerHost=%d MaxIdleConnsPerHost=%d, want 32/32", tr.MaxConnsPerHost, tr.MaxIdleConnsPerHost)
	}

	var gotMethod, gotRef string
	var bodySent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotRef = r.Header.Get("Referer")
		w.Header().Set("Content-Length", strconv.Itoa(1<<20))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			n, _ := w.Write(make([]byte, 4096))
			bodySent.Add(int64(n))
		}
	}))
	defer srv.Close()

	if err := PrewarmConnection(context.Background(), srv.URL+"/next.mp4", StreamOptions{
		Headers: map[string]string{"Referer": "https://www.douyin.com/"},
		Client:  srv.Client(),
	}); err != nil {
		t.Fatalf("PrewarmConnection failed: %v", err)
	}
	if gotMethod != http.MethodHead || gotRef != "https://www.douyin.com/" || bodySent.Load() != 0 {
		t.Fatalf("prewarm request: method=%q referer=%q bodySent=%d", gotMethod, gotRef, bodySent.Load())
	}
}

func TestTrimCachesEmptiesSABRDASHAndFLV(t *testing.T) {
	// 1. VOD SABR plan with video + audio segCache and audio sampleCache.
	vodSABR := &sabrPlan{
		video: newSABRTrackState(SABRTrack{Itag: 137}),
		audio: newSABRTrackState(SABRTrack{Itag: 140}),
	}
	vodSABR.video.putSeg(1, make([]byte, 4096))
	vodSABR.video.putSeg(2, make([]byte, 8192))
	vodSABR.audio.putSeg(1, make([]byte, 2048))
	vodSABR.audio.mu.Lock()
	vodSABR.audio.sampleOrder = []int{1}
	vodSABR.audio.sampleCache[1] = []fMP4Sample{{Data: []byte("audio-sample")}}
	vodSABR.audio.mu.Unlock()

	// 2. Live SABR plan with one expired segment and one grace-protected segment.
	liveSABR := &sabrPlan{
		video: newSABRTrackState(SABRTrack{Itag: 137}),
	}
	liveSABR.video.live = true
	liveSABR.video.putSegAt(10, make([]byte, 1024), 10000, 2000)
	liveSABR.video.putSegAt(11, make([]byte, 2048), 12000, 2000)
	liveSABR.video.mu.Lock()
	liveSABR.video.livePublishedThrough = 11
	liveSABR.video.liveUntil[10] = time.Now().Add(-time.Minute) // expired
	liveSABR.video.liveUntil[11] = time.Now().Add(time.Minute)  // active grace window
	liveSABR.video.mu.Unlock()

	// 3. DASH plan with both tracks populated.
	dash := &dashPlan{
		video: &dashTrackState{
			segOrder: []int{0, 1},
			segCache: map[int][]fMP4Sample{0: {{Data: []byte("v0")}}, 1: {{Data: []byte("v1")}}},
		},
		audio: &dashTrackState{
			segOrder: []int{0, 1},
			segCache: map[int][]fMP4Sample{
				0: {{Data: []byte("a0")}},
				1: {{Data: []byte("a1")}},
			},
		},
	}

	// 4. FLV VOD plan with muxed segment cache.
	flv := &flvPlan{
		cache: []flvSeg{
			{seq: 0, data: make([]byte, 4096)},
			{seq: 1, data: make([]byte, 4096)},
		},
	}

	// Register routes on localProxy so TrimCaches() exercises trimRouteCaches().
	keys := []string{"test-trim-vod-sabr", "test-trim-live-sabr", "test-trim-dash", "test-trim-flv"}
	localProxy.mu.Lock()
	localProxy.routes[keys[0]] = &proxyRoute{sabr: vodSABR}
	localProxy.routes[keys[1]] = &proxyRoute{sabr: liveSABR}
	localProxy.routes[keys[2]] = &proxyRoute{dash: dash}
	localProxy.routes[keys[3]] = &proxyRoute{flv: flv}
	localProxy.mu.Unlock()
	t.Cleanup(func() {
		localProxy.mu.Lock()
		for _, k := range keys {
			delete(localProxy.routes, k)
		}
		localProxy.mu.Unlock()
	})

	// Run TrimCaches concurrently with cache reads to verify race safety.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 8 {
			_, _ = vodSABR.video.getSeg(1)
			_, _ = liveSABR.video.getSeg(11)
		}
	}()
	go func() {
		defer wg.Done()
		for range 4 {
			TrimCaches()
		}
	}()
	wg.Wait()

	// Verify VOD SABR caches are completely emptied and counters reset.
	vodSABR.video.mu.Lock()
	if len(vodSABR.video.segCache) != 0 || len(vodSABR.video.segOrder) != 0 || vodSABR.video.segBytes != 0 {
		t.Fatalf("VOD SABR video cache not emptied: len=%d order=%d bytes=%d", len(vodSABR.video.segCache), len(vodSABR.video.segOrder), vodSABR.video.segBytes)
	}
	vodSABR.video.mu.Unlock()
	vodSABR.audio.mu.Lock()
	if len(vodSABR.audio.segCache) != 0 || vodSABR.audio.segBytes != 0 || len(vodSABR.audio.sampleCache) != 0 || len(vodSABR.audio.sampleOrder) != 0 {
		t.Fatalf("VOD SABR audio cache not emptied: seg=%d bytes=%d sample=%d", len(vodSABR.audio.segCache), vodSABR.audio.segBytes, len(vodSABR.audio.sampleCache))
	}
	vodSABR.audio.mu.Unlock()

	// Verify Live SABR evicted expired seg 10 while keeping active grace seg 11.
	liveSABR.video.mu.Lock()
	if _, ok := liveSABR.video.segCache[10]; ok {
		t.Fatal("live SABR expired segment 10 was not evicted")
	}
	if _, ok := liveSABR.video.segCache[11]; !ok {
		t.Fatal("live SABR grace-protected segment 11 was unexpectedly evicted")
	}
	if liveSABR.video.segBytes != 2048 {
		t.Fatalf("live SABR segBytes = %d, want 2048", liveSABR.video.segBytes)
	}
	liveSABR.video.mu.Unlock()

	// Verify DASH audio and video segment caches are emptied.
	dash.audio.segMu.Lock()
	if len(dash.audio.segCache) != 0 || len(dash.audio.segOrder) != 0 {
		t.Fatalf("DASH audio segCache not emptied: len=%d order=%d", len(dash.audio.segCache), len(dash.audio.segOrder))
	}
	dash.audio.segMu.Unlock()
	dash.video.segMu.Lock()
	if len(dash.video.segCache) != 0 || len(dash.video.segOrder) != 0 {
		t.Fatalf("DASH video segCache not emptied: len=%d order=%d", len(dash.video.segCache), len(dash.video.segOrder))
	}
	dash.video.segMu.Unlock()

	// Verify FLV cache is emptied.
	flv.mu.Lock()
	if len(flv.cache) != 0 {
		t.Fatalf("FLV cache not emptied: len=%d", len(flv.cache))
	}
	flv.mu.Unlock()
}
