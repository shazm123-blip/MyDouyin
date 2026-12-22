package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMP4CencParsersRejectExcessiveCounts(t *testing.T) {
	// stsz with uniform=0 and count=0xFFFFFFFF in 12 bytes
	stsz := make([]byte, 12)
	binary.BigEndian.PutUint32(stsz[8:12], 0xFFFFFFFF)
	if _, err := parseStsz(stsz); err == nil {
		t.Fatal("parseStsz should reject 0xFFFFFFFF count")
	}

	// senc with count=0xFFFFFFFF in 8 bytes
	senc := make([]byte, 8)
	binary.BigEndian.PutUint32(senc[4:8], 0xFFFFFFFF)
	if _, err := parseSenc(senc, trackEncInfo{perSampleIVSize: 8}); err == nil {
		t.Fatal("parseSenc should reject 0xFFFFFFFF count")
	}

	// saiz with defSize=16 and count=0x80000000 in 9 bytes
	saiz := make([]byte, 9)
	saiz[4] = 16
	binary.BigEndian.PutUint32(saiz[5:9], 0x80000000)
	if _, err := parseSaiz(saiz); err == nil {
		t.Fatal("parseSaiz should reject 0x80000000 count")
	}

	// readAuxSencEntries guard even if saiz struct constructed directly
	p := &cencPlan{}
	if _, err := p.readAuxSencEntries(
		context.Background(), 0, nil, 0,
		saioInfo{offsets: []uint64{0}},
		saizInfo{defaultSize: 16, sampleCount: 0x80000000},
		nil, trackEncInfo{perSampleIVSize: 8},
	); err == nil {
		t.Fatal("readAuxSencEntries should reject excessive sampleCount")
	}

	// parseDashTraf trun with zero per-sample flags and huge count
	tfhdPayload := make([]byte, 8)
	binary.BigEndian.PutUint32(tfhdPayload[4:8], 1)
	tfhdBox := buildMP4Box("tfhd", tfhdPayload)
	trunPayload := make([]byte, 8)
	binary.BigEndian.PutUint32(trunPayload[4:8], 0x80000000)
	trunBox := buildMP4Box("trun", trunPayload)
	trafBox := buildMP4Box("traf", append(tfhdBox, trunBox...))
	moofBox := buildMP4Box("moof", trafBox)
	boxes, err := parseBoxes(moofBox, 0)
	if err != nil || len(boxes) == 0 {
		t.Fatalf("failed to parse synthetic moof: %v", err)
	}
	trafBoxes, err := parseBoxes(boxes[0].payload(moofBox, 0), boxes[0].payloadOffset())
	if err != nil || len(trafBoxes) == 0 {
		t.Fatalf("failed to parse synthetic traf: %v", err)
	}
	if _, err := parseDashTraf(moofBox, boxes[0], trafBoxes[0], nil, &InitTrackMeta{TrackID: 1}); err == nil {
		t.Fatal("parseDashTraf should reject excessive trun sample count")
	}
}

func TestBinaryDemuxersMalformedNoPanic(t *testing.T) {
	// 1. FLV AMF0 StrictArray with count = 0x80000000 must not panic.
	amf := amf0{b: []byte{10, 0x80, 0x00, 0x00, 0x00}}
	_ = amf.value(0)
	if !amf.err {
		t.Fatal("expected amf0 error for huge StrictArray count")
	}

	// 2. bitReader.readBits / skipBits negative or huge n must not overflow/panic.
	br := &bitReader{data: []byte{0xFF, 0xFF}, bitPos: 8}
	if _, err := br.readBits(0x7FFFFFFF); err == nil {
		t.Fatal("expected error for huge readBits")
	}
	if _, err := br.readBits(-1); err == nil {
		t.Fatal("expected error for negative readBits")
	}
	if err := br.skipBits(0x7FFFFFFF); err == nil {
		t.Fatal("expected error for huge skipBits")
	}
}

func TestFetchBudgetPostRedirectStripsAuthAndBlocksPrivate(t *testing.T) {
	// Target 1: redirect POST to private host blocked when dialGuard.blockPrivate is set.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/private", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)

	ctx := context.WithValue(context.Background(), dialGuardKey{}, &dialGuard{blockPrivate: true})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/sabr", bytes.NewReader([]byte("body")))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Cookie", "sid=1")
	resp, err := fetch(&http.Client{}, req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected POST redirect to loopback to be blocked under dialGuard")
	}
	if !strings.Contains(err.Error(), "blocked redirect") {
		t.Fatalf("unexpected error: %v", err)
	}

	// Target 2: sabrPlan.applyRedirectLocked rejects file:// and private redirect URLs.
	p := &sabrPlan{sabrURL: "https://rr1.googlevideo.com/videoplayback"}
	p.applyRedirectLocked(ctx, "file:///etc/passwd")
	if p.sabrURL != "https://rr1.googlevideo.com/videoplayback" {
		t.Fatalf("file:// redirect mutated sabrURL to %q", p.sabrURL)
	}
	p.applyRedirectLocked(ctx, "http://169.254.169.254/latest/meta-data/")
	if p.sabrURL != "https://rr1.googlevideo.com/videoplayback" {
		t.Fatalf("private redirect mutated sabrURL to %q", p.sabrURL)
	}
}
