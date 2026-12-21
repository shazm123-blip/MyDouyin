package dongpian

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"douyin/internal/httpbody"
)

const (
	tsPacketSize          = 188
	legacyTSSyncPeek      = 8192
	extendedTSSyncPeek    = 65536
	legacyTSProbeMaxBytes = 131072
	legacyTSProbeTimeout  = 3 * time.Second
	maxM3U8ProbeBodyBytes = 4 << 20
)

var (
	mp3RatesV1     = [...]int{44100, 48000, 32000}
	mp3RatesV2     = [...]int{22050, 24000, 16000}
	mp3RatesV25    = [...]int{11025, 12000, 8000}
	mp3BitrateL3V1 = [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitrateL3V2 = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mp3BitrateL2V1 = [...]int{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0}
	mp3BitrateL1V1 = [...]int{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0}
	mp3BitrateL1V2 = [...]int{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0}

	reStreamInfCodecs = regexp.MustCompile(`(?:^|,)CODECS="([^"]+)"`)
	reExtXKeyMethod   = regexp.MustCompile(`(?:^|,)METHOD=([^,\s]+)`)
)

func findTSSyncOffset(data []byte, maxPeek int) int {
	if len(data) < tsPacketSize {
		return -1
	}
	if len(data) < 3*tsPacketSize {
		for i := 0; i <= len(data)-tsPacketSize; i++ {
			if data[i] == 0x47 && (i+tsPacketSize >= len(data) || data[i+tsPacketSize] == 0x47) {
				return i
			}
		}
		return -1
	}
	limit := min(len(data)-2*tsPacketSize-1, maxPeek)
	for i := 0; i <= limit; i++ {
		if data[i] == 0x47 && data[i+tsPacketSize] == 0x47 && data[i+2*tsPacketSize] == 0x47 {
			return i
		}
	}
	return -1
}

func mp3FrameLengthAt(b []byte, off int) int {
	if off+4 > len(b) || b[off] != 0xff || (b[off+1]&0xe0) != 0xe0 {
		return 0
	}
	ver := (b[off+1] >> 3) & 0x03
	layer := (b[off+1] >> 1) & 0x03
	brIdx := (b[off+2] >> 4) & 0x0f
	srIdx := (b[off+2] >> 2) & 0x03
	pad := int((b[off+2] >> 1) & 0x01)
	if ver == 1 || layer == 0 || brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return 0
	}
	var sr int
	switch ver {
	case 3:
		sr = mp3RatesV1[srIdx]
	case 2:
		sr = mp3RatesV2[srIdx]
	default:
		sr = mp3RatesV25[srIdx]
	}
	if sr == 0 {
		return 0
	}
	var kbps, frameLen int
	switch layer {
	case 3:
		if ver == 3 {
			kbps = mp3BitrateL1V1[brIdx]
		} else {
			kbps = mp3BitrateL1V2[brIdx]
		}
		frameLen = ((12*kbps*1000)/sr + pad) * 4
	case 2:
		if ver == 3 {
			kbps = mp3BitrateL2V1[brIdx]
		} else {
			kbps = mp3BitrateL3V2[brIdx]
		}
		frameLen = (144*kbps*1000)/sr + pad
	default:
		if ver == 3 {
			kbps = mp3BitrateL3V1[brIdx]
		} else {
			kbps = mp3BitrateL3V2[brIdx]
		}
		mult := 72
		if ver == 3 {
			mult = 144
		}
		frameLen = (mult*kbps*1000)/sr + pad
	}
	if kbps > 0 && frameLen >= 4 {
		return frameLen
	}
	return 0
}

func tsHeadDropsHEVCAudioOnLegacyHost(data []byte) bool {
	start := findTSSyncOffset(data, extendedTSSyncPeek)
	if start < 0 {
		return false
	}

	var (
		pmtPID      uint16
		havePMT     bool
		hasHEVC     bool
		videoPID    uint16
		audioPID    uint16
		audioType   byte
		hasSPS      bool
		hasPPS      bool
		hasAudioCfg bool
		vBuf        []byte
		aBuf        []byte
	)

	popPESPayload := func(buf *[]byte) []byte {
		pes := *buf
		if len(pes) == 0 {
			return nil
		}
		*buf = pes[:0]
		if len(pes) < 9 || pes[0] != 0x00 || pes[1] != 0x00 || pes[2] != 0x01 {
			return nil
		}
		payOff := 9 + int(pes[8])
		if payOff >= len(pes) {
			return nil
		}
		return pes[payOff:]
	}

	flushVideoPES := func() {
		payload := popPESPayload(&vBuf)
		if payload == nil {
			return
		}
		for i := 0; i+5 <= len(payload); i++ {
			if payload[i] == 0x00 && payload[i+1] == 0x00 && payload[i+2] == 0x01 {
				nalType := (payload[i+3] >> 1) & 0x3f
				if nalType == 33 {
					hasSPS = true
				} else if nalType == 34 {
					hasPPS = true
				}
				i += 2
			}
		}
	}

	flushAudioPES := func() {
		payload := popPESPayload(&aBuf)
		if payload == nil || hasAudioCfg {
			return
		}
		if audioType == 0x03 || audioType == 0x04 {
			for off := 0; off+4 <= len(payload); {
				frameLen := mp3FrameLengthAt(payload, off)
				if frameLen <= 0 {
					off++
					continue
				}
				if off+frameLen <= len(payload) {
					hasAudioCfg = true
				}
				break
			}
			return
		}
		for off := 0; off+7 <= len(payload); {
			if payload[off] != 0xff || (payload[off+1]&0xf0) != 0xf0 {
				off++
				continue
			}
			hdrLen := 9
			if (payload[off+1] & 0x01) != 0 {
				hdrLen = 7
			}
			freqIdx := (payload[off+2] >> 2) & 0x0f
			frameLen := (int(payload[off+3]&0x03) << 11) | (int(payload[off+4]) << 3) | int((payload[off+5]>>5)&0x07)
			if freqIdx >= 13 || frameLen < hdrLen {
				break
			}
			hasAudioCfg = true
			break
		}
	}

	for off := start; off+tsPacketSize <= len(data); off += tsPacketSize {
		if data[off] != 0x47 {
			next := findTSSyncOffset(data[off+1:], extendedTSSyncPeek)
			if next < 0 {
				break
			}
			off += next - (tsPacketSize - 1)
			continue
		}
		pusi := (data[off+1] & 0x40) != 0
		pid := (uint16(data[off+1]&0x1f) << 8) | uint16(data[off+2])
		afc := (data[off+3] >> 4) & 0x03
		if afc == 0 || afc == 2 {
			continue
		}
		payOff := 4
		if afc == 3 {
			payOff = 5 + int(data[off+4])
			if payOff >= tsPacketSize {
				continue
			}
		}
		payload := data[off+payOff : off+tsPacketSize]

		if pid == 0 {
			sec := payload
			if pusi {
				if len(sec) < 1 || 1+int(sec[0]) >= len(sec) {
					continue
				}
				sec = sec[1+int(sec[0]):]
			}
			if len(sec) >= 12 && sec[0] == 0x00 {
				secLen := (int(sec[1]&0x0f) << 8) | int(sec[2])
				end := min(len(sec), 3+secLen-4)
				for p := 8; p+4 <= end; p += 4 {
					progNum := (uint16(sec[p]) << 8) | uint16(sec[p+1])
					if progNum != 0 {
						pmtPID = (uint16(sec[p+2]&0x1f) << 8) | uint16(sec[p+3])
						break
					}
				}
			}
			continue
		}

		if pmtPID != 0 && pid == pmtPID && !havePMT {
			sec := payload
			if pusi {
				if len(sec) < 1 || 1+int(sec[0]) >= len(sec) {
					continue
				}
				sec = sec[1+int(sec[0]):]
			}
			if len(sec) >= 12 && sec[0] == 0x02 {
				secLen := (int(sec[1]&0x0f) << 8) | int(sec[2])
				progInfoLen := (int(sec[10]&0x0f) << 8) | int(sec[11])
				end := min(len(sec), 3+secLen-4)
				var vPID, aPID uint16
				var aTyp byte
				var hevc bool
				for p := 12 + progInfoLen; p+5 <= end; {
					st := sec[p]
					elemPID := (uint16(sec[p+1]&0x1f) << 8) | uint16(sec[p+2])
					esInfoLen := (int(sec[p+3]&0x0f) << 8) | int(sec[p+4])
					p += 5 + esInfoLen
					if st == 0x1b {
						if vPID == 0 {
							vPID = elemPID
						}
					} else if st == 0x24 {
						if !hevc {
							vPID = elemPID
							hevc = true
						}
					} else if st == 0x0f || st == 0x03 || st == 0x04 {
						if aPID == 0 {
							aPID = elemPID
							aTyp = st
						}
					}
				}
				if vPID != 0 || aPID != 0 {
					havePMT = true
					hasHEVC = hevc
					videoPID = vPID
					audioPID = aPID
					audioType = aTyp
					if !hasHEVC {
						return false
					}
					if start > legacyTSSyncPeek {
						return true
					}
				}
			}
			continue
		}

		if !havePMT || !hasHEVC {
			continue
		}

		if pid == videoPID {
			if pusi {
				flushVideoPES()
				vBuf = append(vBuf, payload...)
			} else if len(vBuf) > 0 {
				vBuf = append(vBuf, payload...)
			}
		} else if audioPID != 0 && pid == audioPID {
			if pusi {
				flushAudioPES()
				aBuf = append(aBuf, payload...)
			} else if len(aBuf) > 0 {
				aBuf = append(aBuf, payload...)
			}
		}

		if hasSPS && hasPPS && (audioPID == 0 || hasAudioCfg) {
			return false
		}
	}

	flushVideoPES()
	flushAudioPES()
	if !havePMT || !hasHEVC {
		return false
	}
	if !hasSPS || !hasPPS {
		return true
	}
	return audioPID != 0 && !hasAudioCfg
}

func resolveRefURL(baseURL, ref string) string {
	b, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return ""
	}
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return ""
	}
	return b.ResolveReference(r).String()
}

func firstPotentialHEVCVariantURL(masterText, baseURL string) string {
	pending := false
	pureAVC := false
	for _, rawLine := range strings.Split(masterText, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			pending = true
			pureAVC = false
			if m := reStreamInfCodecs.FindStringSubmatch(line[len("#EXT-X-STREAM-INF:"):]); len(m) > 1 {
				codecs := m[1]
				pureAVC = (strings.HasPrefix(codecs, "avc1.") || strings.Contains(codecs, ",avc1.")) &&
					!strings.Contains(codecs, "hvc1") &&
					!strings.Contains(codecs, "hev1")
			}
		} else if pending && line != "" && !strings.HasPrefix(line, "#") {
			pending = false
			if !pureAVC {
				if resolved := resolveRefURL(baseURL, line); resolved != "" {
					return resolved
				}
			}
		}
	}
	return ""
}

type m3u8FirstSegment struct {
	segURL    string
	brStart   int
	brEnd     int
	hasBR     bool
	encrypted bool
}

func firstMediaSegmentFromM3U8(mediaText, baseURL string) m3u8FirstSegment {
	var pendingBR string
	var encrypted bool
	for _, rawLine := range strings.Split(mediaText, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-KEY:") {
			if m := reExtXKeyMethod.FindStringSubmatch(line[len("#EXT-X-KEY:"):]); len(m) > 1 {
				method := strings.ToUpper(strings.Trim(m[1], `"`))
				if method != "" && method != "NONE" {
					encrypted = true
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-BYTERANGE:") {
			pendingBR = strings.Trim(strings.TrimSpace(line[len("#EXT-X-BYTERANGE:"):]), `"`)
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		segURL := resolveRefURL(baseURL, line)
		if segURL == "" {
			return m3u8FirstSegment{encrypted: encrypted}
		}
		if pendingBR != "" {
			lenStr, startStr, hasAt := strings.Cut(pendingBR, "@")
			if !hasAt {
				startStr = "0"
			}
			byteLen, err1 := strconv.Atoi(strings.TrimSpace(lenStr))
			byteStart, err2 := strconv.Atoi(strings.TrimSpace(startStr))
			if err1 == nil && err2 == nil && byteLen > 0 && byteStart >= 0 {
				return m3u8FirstSegment{
					segURL:    segURL,
					brStart:   byteStart,
					brEnd:     byteStart + byteLen - 1,
					hasBR:     true,
					encrypted: encrypted,
				}
			}
		}
		return m3u8FirstSegment{segURL: segURL, encrypted: encrypted}
	}
	return m3u8FirstSegment{encrypted: encrypted}
}

func (c *Client) fetchTextWithTimeout(ctx context.Context, rawURL string, timeout time.Duration) (text, finalURL string, ok bool) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(tctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", false
	}
	b, err := httpbody.Read(resp, maxM3U8ProbeBodyBytes)
	if err != nil {
		return "", "", false
	}
	fu := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		fu = resp.Request.URL.String()
	}
	return string(b), fu, true
}

func (c *Client) fetchSegmentProbeHead(ctx context.Context, segURL string, rangeStart, rangeEnd, maxReadBytes int, timeout time.Duration) []byte {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(tctx, http.MethodGet, segURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rangeStart, rangeEnd))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxReadBytes)))
	if err != nil && len(data) == 0 {
		return nil
	}
	return data
}

func (c *Client) legacyHostDropsHEVCAudio(ctx context.Context, m3u8URL string) bool {
	mediaText, mediaURL, ok := c.fetchTextWithTimeout(ctx, m3u8URL, legacyTSProbeTimeout)
	if !ok {
		return false
	}
	if strings.Contains(mediaText, "#EXT-X-STREAM-INF:") {
		variantURL := firstPotentialHEVCVariantURL(mediaText, mediaURL)
		if variantURL == "" {
			return false
		}
		mediaText, mediaURL, ok = c.fetchTextWithTimeout(ctx, variantURL, legacyTSProbeTimeout)
		if !ok {
			return false
		}
	}
	if !strings.Contains(mediaText, "#EXTINF:") || strings.Contains(mediaText, "#EXT-X-MAP:") {
		return false
	}
	seg := firstMediaSegmentFromM3U8(mediaText, mediaURL)
	if seg.segURL == "" || seg.encrypted {
		return false
	}
	rangeStart := 0
	rangeEnd := legacyTSProbeMaxBytes - 1
	maxRead := legacyTSProbeMaxBytes * 2
	if seg.hasBR {
		rangeStart = seg.brStart
		rangeEnd = min(seg.brEnd, seg.brStart+legacyTSProbeMaxBytes-1)
		maxRead = min(legacyTSProbeMaxBytes*2, seg.brEnd-seg.brStart+1)
	}
	head := c.fetchSegmentProbeHead(ctx, seg.segURL, rangeStart, rangeEnd, maxRead, legacyTSProbeTimeout)
	if len(head) < tsPacketSize {
		return false
	}
	return tsHeadDropsHEVCAudioOnLegacyHost(head)
}
