//go:build coreheadless

package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type DASHNodeStat struct {
	Host string
	Mbps float64
}

type DASHAccelConfig struct {
	Conns     int
	Lookahead int
	Nodes     map[string]DASHNodeStat
}

type DASHAccelStats struct {
	Conns      int
	Mbps       float64
	Prefetched int
	Nodes      []DASHNodeStat
}

type DASHAccel struct {
	lookahead int
}

type aheadEntry struct{}

type aheadCache struct {
	entries map[int]*aheadEntry
}

func (c *aheadCache) clear(*DASHAccel) {
	if c == nil {
		return
	}
	clear(c.entries)
}

func NewDASHAccel(DASHAccelConfig) *DASHAccel { return nil }

func (a *DASHAccel) Close() {}

func (a *DASHAccel) Stats() DASHAccelStats { return DASHAccelStats{} }

func (p *dashPlan) fetchAccel(context.Context, *dashTrackState, int64, int64) ([]byte, error) {
	return nil, errors.New("dash accel unavailable")
}

func (p *dashPlan) serveAccel(context.Context, http.ResponseWriter, *http.Request, *dashTrackState, string) bool {
	return false
}

func urlHosts(urls []string) []string {
	hosts := make([]string, len(urls))
	for i, raw := range urls {
		if u, err := url.Parse(raw); err == nil {
			hosts[i] = strings.ToLower(u.Host)
		}
	}
	return hosts
}

func writeRangeHeaders(w http.ResponseWriter, contentType string, start, end, total int64, partial bool) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	h.Set("Cache-Control", "no-store")
	if !partial {
		w.WriteHeader(http.StatusOK)
		return
	}
	h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.WriteHeader(http.StatusPartialContent)
}
